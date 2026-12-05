package middleware

import (
	"net/http"
)

const (
	cspHeader          = "Content-Security-Policy"
	rpHeader           = "Referrer-Policy"
	frameOptionsHeader = "X-Frame-Options"
	nosniffHeader      = "X-Content-Type-Options"
)

type csp struct {
	h    http.Handler
	opts CSPOptions
}

type CSPOptions struct {
	Policy         string
	ReferrerPolicy string
	Frame          string
}

func (c csp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// only add a CSP if one is not already set
	if existing := w.Header().Get(cspHeader); existing == "" {
		w.Header().Add(cspHeader, c.opts.Policy)
	}

	// only add a Referrer Policy if one is not already set
	if existing := w.Header().Get(rpHeader); existing == "" {
		w.Header().Add(rpHeader, c.opts.ReferrerPolicy)
	}

	// Always declare nosniff, like X-Frame-Options below: a response must never
	// be sniffed into an unexpected content type, and a single authoritative
	// value keeps the header unambiguous.
	w.Header().Set(nosniffHeader, "nosniff")

	w.Header().Set(frameOptionsHeader, c.opts.Frame)

	c.h.ServeHTTP(w, r)
}

func ContentSecurityPolicy(o CSPOptions) func(http.Handler) http.Handler {
	fn := func(h http.Handler) http.Handler {
		return csp{h, o}
	}
	return fn
}
