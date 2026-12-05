package server

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/andreimarcu/linx-server/expiry"
	"github.com/andreimarcu/linx-server/helpers"
	"github.com/andreimarcu/linx-server/internal/middleware"
)

// writeTrackingResponseWriter records whether anything has been written yet, so
// a backend error can still be turned into a 500 for the client instead of
// appending an error page to an already committed response.
type writeTrackingResponseWriter struct {
	http.ResponseWriter
	wroteHeader bool
}

func (w *writeTrackingResponseWriter) WriteHeader(code int) {
	w.wroteHeader = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *writeTrackingResponseWriter) Write(b []byte) (int, error) {
	w.wroteHeader = true
	return w.ResponseWriter.Write(b)
}

// ReadFrom keeps the sendfile fast path available to http.ServeContent now that
// the response writer is wrapped. Where the standard library has no sendfile
// (Windows), it copies in 32 KiB pieces, and a larger buffer here saves a write
// syscall for every piece of a download.
func (w *writeTrackingResponseWriter) ReadFrom(r io.Reader) (int64, error) {
	w.wroteHeader = true
	if _, isFile := r.(*os.File); !isFile || runtime.GOOS != "windows" {
		if rf, ok := w.ResponseWriter.(io.ReaderFrom); ok {
			return rf.ReadFrom(r)
		}
	}
	return helpers.CopyBuffered(w.ResponseWriter, r)
}

func (w *writeTrackingResponseWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *writeTrackingResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func fileServeHandler(w http.ResponseWriter, r *http.Request) {
	fileName := r.PathValue("name")

	metadata, err := checkFile(fileName)
	if err == backends.NotFoundErr {
		notFoundHandler(w, r)
		return
	} else if err != nil {
		oopsHandler(w, r, RespAUTO, "Corrupt metadata.")
		return
	}

	if src, err := checkAccessKey(r, &metadata); err != nil {
		// remove invalid cookie
		if src == accessKeySourceCookie {
			setAccessKeyCookies(w, r, fileName, "", time.Unix(0, 0))
		}
		unauthorizedHandler(w, r)

		return
	}

	if !Config.AllowHotlink {
		referer := r.Header.Get("Referer")
		u, _ := url.Parse(referer)
		p, _ := url.Parse(getSiteURL(r))
		if referer != "" && !middleware.SameOrigin(u, p) {
			http.Redirect(w, r, Config.SitePath+fileName, 303)
			return
		}
	}

	w.Header().Set("Content-Security-Policy", Config.FileContentSecurityPolicy)
	w.Header().Set("Referrer-Policy", Config.FileReferrerPolicy)
	// An HTML document served from this host is a page on this host: it can
	// phish and it can start a same-origin GET. Attachment keeps the browser
	// from rendering it. SVG stays inline so a preview can show it; its
	// scripts and forms are refused by the file policy.
	if metadata.Mimetype == "text/html" || metadata.Mimetype == "application/xhtml+xml" {
		w.Header().Set("Content-Disposition", "attachment")
	}

	w.Header().Set("Content-Type", metadata.Mimetype)
	w.Header().Set("Content-Length", strconv.FormatInt(metadata.Size, 10))
	w.Header().Set("Etag", fmt.Sprintf("\"%s\"", metadata.Sha256sum))
	w.Header().Set("Cache-Control", "public, no-cache")

	if done := checkETagPreconditions(w, r); done {
		return
	}

	if r.Method != "HEAD" {
		tracked := &writeTrackingResponseWriter{ResponseWriter: w}
		if err := storageBackend.ServeFile(fileName, tracked, r); err != nil {
			if tracked.wroteHeader {
				// The response is already on the wire; nothing sane can be
				// appended to it.
				return
			}

			// Drop the headers that describe the file body before rendering the
			// error, otherwise the stale Content-Length would truncate it.
			for _, header := range []string{"Content-Length", "Content-Type", "Content-Disposition", "Content-Range", "Etag", "Cache-Control", "Accept-Ranges"} {
				w.Header().Del(header)
			}

			if err == backends.NotFoundErr {
				notFoundHandler(w, r)
				return
			}

			log.Printf("serve %s: %v", fileName, err)
			oopsHandler(w, r, RespAUTO, "Could not read the file.")
			return
		}
	}
}

// checkETagPreconditions evaluates the If-Match and If-None-Match request
// preconditions against the ETag already set on the response. Matching follows
// RFC 9110 section 13: If-Match uses the strong comparison function and
// If-None-Match the weak one. The If-Modified-Since and If-Unmodified-Since
// conditions are not evaluated here: this handler has no meaningful
// modification time, and the localfs backend streams the file through
// http.ServeContent, which evaluates them against the stored file's real
// modification time. done reports whether a response has been written.
func checkETagPreconditions(w http.ResponseWriter, r *http.Request) (done bool) {
	etag := w.Header().Get("Etag")
	if etag == "" {
		return false
	}

	if ifMatch := r.Header.Get("If-Match"); ifMatch != "" && !etagListMatches(ifMatch, etag, true) {
		w.WriteHeader(http.StatusPreconditionFailed)
		return true
	}

	if ifNoneMatch := r.Header.Get("If-None-Match"); ifNoneMatch != "" && etagListMatches(ifNoneMatch, etag, false) {
		if r.Method == "GET" || r.Method == "HEAD" {
			// RFC 9110 section 15.4.5: a 304 has no body, so drop the
			// representation headers that describe one.
			w.Header().Del("Content-Type")
			w.Header().Del("Content-Length")
			w.WriteHeader(http.StatusNotModified)
		} else {
			w.WriteHeader(http.StatusPreconditionFailed)
		}
		return true
	}

	return false
}

// etagListMatches reports whether a comma-separated If-Match / If-None-Match
// value matches etag. A "*" item matches any existing representation; other
// items are compared with the strong comparison function when strong is true
// and with the weak one otherwise. Unparseable items are ignored.
func etagListMatches(header, etag string, strong bool) bool {
	for _, item := range strings.Split(header, ",") {
		item = strings.TrimSpace(item)
		if item == "*" {
			return true
		}
		if !validETag(item) {
			continue
		}
		if strong {
			if !strings.HasPrefix(item, "W/") && !strings.HasPrefix(etag, "W/") && item == etag {
				return true
			}
			continue
		}
		if strings.TrimPrefix(item, "W/") == strings.TrimPrefix(etag, "W/") {
			return true
		}
	}
	return false
}

// validETag reports whether s is a syntactically valid entity tag as used by
// If-Match / If-None-Match: either "opaque" or W/"opaque".
func validETag(s string) bool {
	if strings.HasPrefix(s, "W/") {
		s = s[2:]
	}
	return len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"'
}

func checkFile(filename string) (metadata backends.Metadata, err error) {
	// Same lock as an upload of this name. A GET that sees an expired record
	// must not delete the file after an authorized replacement has stored new
	// bytes under it.
	unlock := uploadNameLocks.lock(filename)
	defer unlock()

	metadata, err = storageBackend.Head(filename)
	if err != nil {
		return
	}

	if expiry.IsTsExpired(metadata.Expiry) {
		storageBackend.Delete(filename)
		err = backends.NotFoundErr
		return
	}

	return
}
