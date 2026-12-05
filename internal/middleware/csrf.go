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

// RemoteUploadOriginCheck is StrictReferrerCheck for the state-changing GET
// remote-upload route: requests carrying neither Origin nor Referer (curl,
// scripts) are allowed, while browser requests must come from this site.
func RemoteUploadOriginCheck(r *http.Request, prefix string) bool {
	if fromOtherSite(r) {
		return false
	}
	if r.Header.Get("Origin") == "" && r.Header.Get("Referer") == "" {
		return true
	}
	return StrictReferrerCheck(r, prefix, nil)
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
