package middleware

import (
	"io"
	"log"
	"net"
	"net/http"
	"path"
	"runtime/debug"
	"slices"
	"strings"
)

// responseRecorder captures the status code written by a handler while passing
// through the optional interfaces handlers rely on (io.ReaderFrom for sendfile
// style copies, http.Flusher, and http.ResponseWriter.Unwrap).
type responseRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (r *responseRecorder) WriteHeader(code int) {
	if r.wroteHeader {
		return
	}
	r.wroteHeader = true
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	if !r.wroteHeader {
		r.wroteHeader = true
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

func (r *responseRecorder) ReadFrom(src io.Reader) (int64, error) {
	if !r.wroteHeader {
		r.wroteHeader = true
		r.status = http.StatusOK
	}
	if rf, ok := r.ResponseWriter.(io.ReaderFrom); ok {
		return rf.ReadFrom(src)
	}
	return io.Copy(r.ResponseWriter, src)
}

func (r *responseRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *responseRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

// Recoverer turns a panicking handler into a logged 500 without writing a
// second status line when the handler already started its response.
func Recoverer(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &responseRecorder{ResponseWriter: w}
		defer func() {
			panicValue := recover()
			if panicValue == nil {
				return
			}
			log.Printf("panic serving %s %q: %v\n%s", r.Method, r.URL.Path, panicValue, debug.Stack())
			if rec.wroteHeader {
				return
			}
			http.Error(rec, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		}()

		h.ServeHTTP(rec, r)
	})
}

// RealIP replaces r.RemoteAddr with the client address supplied by a trusted
// front proxy: X-Real-IP wins, otherwise the last address in X-Forwarded-For.
func RealIP(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ip := clientIP(r); ip != "" {
			r.RemoteAddr = ip
		}
		h.ServeHTTP(w, r)
	})
}

// clientIP is the address a trusted proxy claims for the client. X-Real-IP
// wins when it is an address; otherwise the last X-Forwarded-For hop does.
// A value that is not an address is ignored, so a newline cannot forge a
// log line and a stray header cannot replace the connection's address.
func clientIP(r *http.Request) string {
	if ip := validIP(r.Header.Get("X-Real-IP")); ip != "" {
		return ip
	}
	xff := r.Header.Get("X-Forwarded-For")
	if xff == "" {
		return ""
	}
	if i := strings.LastIndexByte(xff, ','); i >= 0 {
		xff = xff[i+1:]
	}
	return validIP(xff)
}

func validIP(value string) string {
	value = strings.TrimSpace(value)
	if net.ParseIP(value) == nil {
		return ""
	}
	return value
}

// probeMethods are the methods SiteNotFound tries a path with to tell an
// unknown address from a wrong method.
var probeMethods = []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete}

// SiteNotFound keeps the site's own 404 page for an address that no method
// serves, whatever the method asks for. http.ServeMux answers 405 to a request
// whose path matches only patterns of other methods, and that would include
// every unknown address, because the 404 page itself can only be registered
// for GET (a method-neutral catch-all would swallow the 405s). So when nothing
// matches the request's method and no method would reach more than the 404
// catch-all for that path, the address is unknown and gets the 404 page; when
// some method would reach a real handler, the request has the wrong method and
// ServeMux's 405 with its Allow header stands.
func SiteNotFound(mux *http.ServeMux, catchAlls []string, notFound http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := mux.Handler(r); pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}

		probe := r.Clone(r.Context())
		for _, method := range probeMethods {
			probe.Method = method
			_, pattern := mux.Handler(probe)
			if pattern != "" && !slices.Contains(catchAlls, pattern) {
				mux.ServeHTTP(w, r)
				return
			}
		}
		notFound.ServeHTTP(w, r)
	})
}

// RejectUncleanPaths answers 404 for dot segments and non-canonical paths
// before http.ServeMux can clean and redirect them. Name routes must never
// resolve dot segments, a literal "/.." would otherwise become a redirect, and
// paths with duplicate slashes must not turn into 301s that the old router
// answered with 404.
func RejectUncleanPaths(h http.Handler, notFound http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, segment := range strings.Split(r.URL.Path, "/") {
			if segment == "." || segment == ".." {
				notFound.ServeHTTP(w, r)
				return
			}
		}

		clean := path.Clean(r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/") && clean != "/" {
			clean += "/"
		}
		if clean != r.URL.Path {
			notFound.ServeHTTP(w, r)
			return
		}

		h.ServeHTTP(w, r)
	})
}
