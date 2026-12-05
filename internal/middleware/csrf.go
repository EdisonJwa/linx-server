package middleware

import (
	"net/http"
	"net/url"
)

// CrossSiteRefusedMessage explains a request the referrer check refused. A
// script that sends neither Origin nor Referer reads what to add, and a
// visitor whose browser extension strips both reads why the page refused.
const CrossSiteRefusedMessage = "Refused: this request did not come from this site, or does not say where it came from. " +
	"A script sends an X-Requested-With header (the API page shows it)."

// Do a strict referrer check, matching against both the Origin header (if
// present) and the Referrer header. If a list of headers is specified, then
// Referrer checking will be skipped if any of those headers are present.
func StrictReferrerCheck(r *http.Request, prefix string, whitelistHeaders []string) bool {
	if fromOtherSite(r) {
		return false
	}

	p, _ := url.Parse(prefix)

	// if there's an Origin header, check it and skip other checks
	if origin := r.Header.Get("Origin"); origin != "" {
		u, _ := url.Parse(origin)
		return SameOrigin(u, p)
	}

	for _, header := range whitelistHeaders {
		if r.Header.Get(header) != "" {
			return true
		}
	}

	referrer := r.Header.Get("Referer")

	u, _ := url.Parse(referrer)
	return SameOrigin(u, p)
}

// HasExplicitHeader reports whether r carries one of headers with a non-empty
// value. A browser does not attach a custom header to a cross-site form or
// image, so its presence shows that a script or a fetch() sent the request.
func HasExplicitHeader(r *http.Request, headers []string) bool {
	for _, header := range headers {
		if r.Header.Get(header) != "" {
			return true
		}
	}
	return false
}

// IsCrossSiteRequest reports whether the request itself says it came from
// another site. A request with no Sec-Fetch-Site, Origin or Referer says
// nothing and is not reported as cross-site; RemoteUploadRequestCheck decides
// whether it carries enough explicit proof instead.
func IsCrossSiteRequest(r *http.Request, prefix string) bool {
	if fromOtherSite(r) {
		return true
	}

	p, _ := url.Parse(prefix)

	// Origin is the browser's own statement and wins over Referer, exactly as
	// it does in StrictReferrerCheck.
	if origin := r.Header.Get("Origin"); origin != "" {
		u, _ := url.Parse(origin)
		return !SameOrigin(u, p)
	}
	if referer := r.Header.Get("Referer"); referer != "" {
		u, _ := url.Parse(referer)
		return !SameOrigin(u, p)
	}
	return false
}

// RemoteUploadRequestCheck is the browser side of the remote-upload routes.
// Sec-Fetch-Site and a stated Origin or Referer must name this site. A
// request that carries none of those headers is a script or a command line
// client, and must then send one of explicitHeaders: a cross-site form cannot
// set one, so an attacker's page cannot start an upload with the visitor's
// ambient credentials. Unlike StrictReferrerCheck, an explicit header does not
// excuse a browser header that names another site.
func RemoteUploadRequestCheck(r *http.Request, prefix string, explicitHeaders []string) bool {
	if fromOtherSite(r) {
		return false
	}

	p, _ := url.Parse(prefix)

	if origin := r.Header.Get("Origin"); origin != "" {
		u, _ := url.Parse(origin)
		return SameOrigin(u, p)
	}
	if referer := r.Header.Get("Referer"); referer != "" {
		u, _ := url.Parse(referer)
		return SameOrigin(u, p)
	}

	return HasExplicitHeader(r, explicitHeaders)
}

// RemoteUploadOriginCheck is RemoteUploadRequestCheck for the legacy remote
// upload GET: a request that carries no browser header must send
// X-Requested-With, so a page on another site cannot make a visitor's browser
// start an upload here.
func RemoteUploadOriginCheck(r *http.Request, prefix string) bool {
	return RemoteUploadRequestCheck(r, prefix, []string{"X-Requested-With"})
}

// fromOtherSite reports what a browser states in Sec-Fetch-Site. A request a
// browser started on another site (or on a sibling subdomain) is refused on
// that word alone: a top-level navigation sends no Origin and its Referer can
// be withheld, so those two alone let a link on another page start an upload
// here, with the visitor's own credentials. A request without the header
// (curl, a script, an old client) is judged by Origin and Referer instead.
func fromOtherSite(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "cross-site", "same-site":
		return true
	}
	return false
}

// Check if two URLs have the same origin
func SameOrigin(u1, u2 *url.URL) bool {
	if u1 == nil || u2 == nil {
		return false
	}
	// host also contains the port if one was specified
	return u1.Scheme != "" && u1.Host != "" &&
		u1.Scheme == u2.Scheme && u1.Host == u2.Host
}
