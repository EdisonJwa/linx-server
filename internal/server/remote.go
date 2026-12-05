package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/andreimarcu/linx-server/internal/middleware"
	"github.com/andreimarcu/linx-server/internal/remote"
)

// maxRemoteUploadFormBody bounds the urlencoded form of POST /upload/remote.
// The route only reads a handful of short fields; an oversized body would be
// held in memory before any of them is looked at.
const maxRemoteUploadFormBody = 64 << 10

// remotePostExplicitHeaders prove that a POST was made by a script or a fetch
// that passed a CORS preflight, not by a form on another site. X-Requested-With
// is what the browser client sends; the Linx headers let API clients that
// already carry a credential use the same route.
var remotePostExplicitHeaders = []string{
	"X-Requested-With",
	"Linx-Api-Key",
	"Linx-Remote-Key",
	"Linx-Access-Key",
	"Linx-Delete-Key",
}

// remoteAuthExplicitHeaders are the headers that authenticate a legacy GET.
// They are also the explicit proof the CSRF gate accepts for it: a valid key
// cannot be attached by a cross-site page.
var remoteAuthExplicitHeaders = []string{"Linx-Api-Key", "Linx-Remote-Key"}

// uploadRemote handles POST /upload/remote (the browser form) and the legacy
// GET /upload?url=... . Both read a URL and store what the remote answers, so
// the request is authenticated, checked against cross-site submission, and
// validated before the remote address is contacted.
func uploadRemote(w http.ResponseWriter, r *http.Request) {
	isPost := r.Method == http.MethodPost

	// Parse the query string once, without touching the body. A secret in the
	// query string is refused explicitly: it is not silently ignored (which
	// would store a file without the protection the caller asked for) and it
	// is never written to the request log.
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		badRequestHandler(w, r, RespAUTO, "Could not retrieve URL: malformed query string")
		return
	}
	if secret := remoteQuerySecret(query); secret != "" {
		badRequestHandler(w, r, RespAUTO, fmt.Sprintf(
			"Refused: the %q parameter must not be sent in the query string; send it in a request header or the form body.", secret))
		return
	}

	if isPost {
		// Bound the form before ParseForm reads it. Encoding a URL and a
		// handful of fields fits this many times over.
		boundUploadBody(w, r)
		r.Body = http.MaxBytesReader(w, r.Body, maxRemoteUploadFormBody)
		if err := r.ParseForm(); err != nil {
			if isRequestTimeout(err) {
				requestTimeoutHandler(w, r, RespAUTO)
				return
			}
			var maxBytesErr *http.MaxBytesError
			msg := "Could not read the remote-upload form."
			if errors.As(err, &maxBytesErr) {
				msg = "The remote-upload form is too large."
			}
			badRequestHandler(w, r, RespAUTO, msg)
			return
		}
	}

	// Credentials come before anything that could fetch a URL. The legacy GET
	// accepts the explicit Linx headers only; HTTP Basic is ambient browser
	// credentials and is not a CSRF-safe substitute. POST also has the global
	// API-key middleware in front of it, which does accept Basic with
	// -basicauth, so the handler mirrors that for the API key alone.
	if !checkRemoteUploadAPIKey(r, isPost) || !checkRemoteUploadKey(r) {
		unauthorizedHandler(w, r)
		return
	}

	rawURL := remoteUploadValue(r, isPost, query, "url")

	// A bare GET /upload is the legacy redirect to the start page. It makes no
	// outbound request, so it needs no further check and stays compatible.
	if !isPost && rawURL == "" {
		http.Redirect(w, r, Config.SitePath, 303)
		return
	}

	siteURL := getSiteURL(r)

	if isPost {
		// The browser sends X-Requested-With; an API client may send one of
		// its credential headers instead. Either way the header is mandatory,
		// and a stated browser origin still has to match this site.
		if !middleware.HasExplicitHeader(r, remotePostExplicitHeaders) ||
			!middleware.RemoteUploadRequestCheck(r, siteURL, remotePostExplicitHeaders) {
			badRequestHandler(w, r, RespAUTO, middleware.CrossSiteRefusedMessage)
			return
		}
	} else if Config.AuthFile == "" && Config.RemoteAuthFile == "" {
		// No credential protects this state-changing GET, so the caller must
		// prove it is a script (or a fetch that preflighted) by naming itself.
		if !middleware.HasExplicitHeader(r, []string{"X-Requested-With"}) ||
			!middleware.RemoteUploadRequestCheck(r, siteURL, []string{"X-Requested-With"}) {
			remoteUploadRefused(w, r, siteURL)
			return
		}
	} else if !middleware.RemoteUploadRequestCheck(r, siteURL, remoteAuthExplicitHeaders) {
		// A valid key is explicit proof already; the check here only ensures
		// a request a browser says came from another site is still refused.
		remoteUploadRefused(w, r, siteURL)
		return
	}

	if rawURL == "" {
		http.Redirect(w, r, Config.SitePath, 303)
		return
	}

	grabURL, err := remote.ValidateURL(rawURL, Config.RemoteUploadsAllowPrivate)
	if err != nil {
		badRequestHandler(w, r, RespAUTO, "Could not retrieve URL: invalid URL")
		return
	}

	upReq := UploadRequest{}
	upReq.filename = path.Base(grabURL.Path)
	upReq.randomBarename = remoteUploadValue(r, isPost, query, "randomize") == "yes"
	upReq.expiry = parseExpiry(remoteUploadValue(r, isPost, query, "expiry"))

	// The access key and delete key may arrive in the headers the API already
	// uses, or (for the browser's urlencoded form) in the body. They are never
	// read from the query string: remoteQuerySecret above refused that.
	upReq.accessKey = r.Header.Get(accessKeyHeaderName)
	if upReq.accessKey == "" && isPost {
		upReq.accessKey = r.PostFormValue(accessKeyParamName)
	}
	upReq.deleteKey = r.Header.Get("Linx-Delete-Key")
	if upReq.deleteKey == "" && isPost {
		upReq.deleteKey = r.PostFormValue("deletekey")
		if upReq.deleteKey == "" {
			upReq.deleteKey = r.PostFormValue("delete_key")
		}
	}

	// A key too short to be accepted is a client error, not a reason to fetch
	// the remote file first and fail after it arrived.
	if err := validateUserKeys(upReq.deleteKey, upReq.accessKey); err != nil {
		badRequestHandler(w, r, RespAUTO, err.Error())
		return
	}

	ctx := r.Context()
	if Config.RemoteUploadTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(Config.RemoteUploadTimeout)*time.Second)
		defer cancel()
	}
	upReq.ctx = ctx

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

	upReq.src = http.MaxBytesReader(w, resp.Body, Config.MaxSize)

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

	if remoteUploadValue(r, isPost, query, "direct_url") == "yes" {
		http.Redirect(w, r, Config.SitePath+Config.SelifPath+upload.Filename, 303)
	} else {
		http.Redirect(w, r, Config.SitePath+upload.Filename, 303)
	}
}

// remoteUploadValue reads a non-secret field from the urlencoded POST body, or
// from the query string for the legacy GET. A POST that puts the field in the
// query instead still works; secrets are not read this way (see
// remoteQuerySecret).
func remoteUploadValue(r *http.Request, isPost bool, query url.Values, name string) string {
	if isPost {
		if value := r.PostFormValue(name); value != "" {
			return value
		}
	}
	return query.Get(name)
}

// remoteQuerySecret returns the name of a credential-looking query parameter,
// or "" when there is none. Matching ignores case and separators so that
// access_key, access-key and accessKey are all refused rather than one spelling
// silently losing the protection the caller asked for.
func remoteQuerySecret(query url.Values) string {
	normalize := strings.NewReplacer("-", "", "_", "").Replace

	names := make([]string, 0, len(query))
	for name := range query {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		switch normalize(strings.ToLower(name)) {
		case "key", "apikey", "accesskey", "deletekey",
			"linxapikey", "linxremotekey", "linxaccesskey", "linxdeletekey":
			return name
		}
	}
	return ""
}

// remoteUploadRefused answers a refused legacy GET. A request a browser says
// came from another site keeps the route's existing 403; a request with no
// browser header and no explicit X-Requested-With is a 400 that explains the
// missing proof.
func remoteUploadRefused(w http.ResponseWriter, r *http.Request, siteURL string) {
	if middleware.IsCrossSiteRequest(r, siteURL) {
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
		return
	}
	badRequestHandler(w, r, RespAUTO, middleware.CrossSiteRefusedMessage)
}

// checkRemoteUploadAPIKey enforces the -authfile API key on the remote-upload
// route. The legacy GET reads the explicit header only; POST also accepts the
// HTTP Basic password when -basicauth is set, matching the global middleware.
func checkRemoteUploadAPIKey(r *http.Request, allowBasic bool) bool {
	if Config.AuthFile == "" {
		return true
	}
	if apiAuthKeys == nil {
		return false
	}

	key := r.Header.Get("Linx-Api-Key")
	if key == "" && allowBasic && Config.BasicAuth {
		if _, password, ok := r.BasicAuth(); ok {
			key = password
		}
	}
	return apiAuthKeys.Check(key)
}

// checkRemoteUploadKey enforces the separate -remoteauthfile key. The key is
// read from Linx-Remote-Key only: never from a URL query string that ends up
// in request logs, and never from HTTP Basic, whose password is ambient.
func checkRemoteUploadKey(r *http.Request) bool {
	if Config.RemoteAuthFile == "" {
		return true
	}
	if remoteAuthKeys == nil {
		return false
	}
	return remoteAuthKeys.Check(r.Header.Get("Linx-Remote-Key"))
}
