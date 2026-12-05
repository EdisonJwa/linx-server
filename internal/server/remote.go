package server

import (
	"context"
	"fmt"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/andreimarcu/linx-server/internal/middleware"
	"github.com/andreimarcu/linx-server/internal/remote"
)

// uploadRemote handles GET /upload?url=... .
func uploadRemote(w http.ResponseWriter, r *http.Request) {
	// Remote upload is a state-changing GET, so browser requests that carry an
	// Origin or Referer must come from this site, like POST /upload.
	if !middleware.RemoteUploadOriginCheck(r, getSiteURL(r)) {
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
		return
	}

	// The -authfile API key applies to this write route even though it is a
	// GET; the global API-key middleware only exempts reads.
	if !checkUploadAPIKey(r) || !checkRemoteUploadKey(r) {
		if Config.BasicAuth {
			rs := ""
			if Config.SiteName != "" {
				rs = fmt.Sprintf(` realm="%s"`, Config.SiteName)
			}
			w.Header().Set("WWW-Authenticate", `Basic`+rs)
		}
		unauthorizedHandler(w, r)
		return
	}

	rawURL := r.FormValue("url")
	if rawURL == "" {
		http.Redirect(w, r, Config.SitePath, 303)
		return
	}

	grabURL, err := remote.ValidateURL(rawURL, Config.RemoteUploadsAllowPrivate)
	if err != nil {
		badRequestHandler(w, r, RespAUTO, "Could not retrieve URL: invalid URL")
		return
	}

	ctx := r.Context()
	if Config.RemoteUploadTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(Config.RemoteUploadTimeout)*time.Second)
		defer cancel()
	}

	client := remote.Client(Config.RemoteUploadsAllowPrivate)
	defer client.CloseIdleConnections()

	resp, err := remote.Fetch(ctx, grabURL, client)
	if err != nil {
		oopsHandler(w, r, RespAUTO, "Could not retrieve URL")
		return
	}
	defer resp.Body.Close()

	// Only what the remote answered successfully is stored: an error page is
	// not the file that was asked for. A size the remote announces over the
	// limit ends the fetch before a byte of it is read.
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		oopsHandler(w, r, RespAUTO, fmt.Sprintf("Could not retrieve URL: the remote answered %d", resp.StatusCode))
		return
	}
	if resp.ContentLength > Config.MaxSize {
		oopsHandler(w, r, RespAUTO, FileTooLargeError.Error())
		return
	}

	upReq := UploadRequest{}
	upReq.filename = path.Base(grabURL.Path)
	upReq.src = http.MaxBytesReader(w, resp.Body, Config.MaxSize)
	upReq.deleteKey = r.FormValue("deletekey")
	// The password is a header or a form body, never the query string: that
	// line is what a proxy logs. Linx-Remote-Key is already refused from the
	// URL for the same reason.
	upReq.accessKey = r.Header.Get(accessKeyHeaderName)
	if upReq.accessKey == "" {
		upReq.accessKey = r.PostFormValue(accessKeyParamName)
	}
	upReq.randomBarename = r.FormValue("randomize") == "yes"
	upReq.expiry = parseExpiry(r.FormValue("expiry"))

	upload, err := processUpload(upReq)

	if strings.EqualFold("application/json", r.Header.Get("Accept")) {
		if err != nil {
			oopsHandler(w, r, RespJSON, safeClientMessage("Could not upload file", err))
			return
		}

		writeUploadJSON(w, r, upload)
		return
	}

	if err != nil {
		oopsHandler(w, r, RespHTML, safeClientMessage("Could not upload file", err))
		return
	}

	if r.FormValue("direct_url") == "yes" {
		http.Redirect(w, r, Config.SitePath+Config.SelifPath+upload.Filename, 303)
	} else {
		http.Redirect(w, r, Config.SitePath+upload.Filename, 303)
	}
}

// requestKey returns the credential for a route from the given header, falling
// back to the HTTP Basic password when -basicauth is enabled.
func requestKey(r *http.Request, header string) string {
	key := r.Header.Get(header)
	if key == "" && Config.BasicAuth {
		if _, password, ok := r.BasicAuth(); ok {
			key = password
		}
	}
	return key
}

// checkUploadAPIKey enforces the -authfile API key on the remote-upload route.
func checkUploadAPIKey(r *http.Request) bool {
	if Config.AuthFile == "" {
		return true
	}
	return apiAuthKeys.Check(requestKey(r, "Linx-Api-Key"))
}

// checkRemoteUploadKey enforces the separate -remoteauthfile key. The key is
// read from Linx-Remote-Key (or HTTP Basic); it is never accepted from the URL
// query string, which ends up in request logs.
func checkRemoteUploadKey(r *http.Request) bool {
	if Config.RemoteAuthFile == "" {
		return true
	}
	return remoteAuthKeys.Check(requestKey(r, "Linx-Remote-Key"))
}
