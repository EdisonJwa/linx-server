package server

import (
	"github.com/andreimarcu/linx-server/internal/middleware"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A browser states in Sec-Fetch-Site where a request was started. That word
// is read before Origin and Referer, and before any whitelisted header: a
// cross-site request never passes on the strength of the two alone.
func TestStrictReferrerCheckRefusesOtherSites(t *testing.T) {
	const site = "http://linx.example.org/"

	cases := []struct {
		name      string
		fetchSite string
		origin    string
		headers   []string
		want      bool
	}{
		{"same origin", "", "http://linx.example.org", nil, true},
		{"other origin", "", "http://evil.example", nil, false},
		{"same origin, cross-site fetch", "cross-site", "http://linx.example.org", nil, false},
		{"same origin, same-site fetch", "same-site", "http://linx.example.org", nil, false},
		{"same origin, same-origin fetch", "same-origin", "http://linx.example.org", nil, true},
		{"a whitelisted header", "", "http://linx.example.org", []string{"Linx-Delete-Key"}, true},
		{"a whitelisted header on a cross-site fetch", "cross-site", "http://linx.example.org", []string{"Linx-Delete-Key"}, false},
		{"a cross-site navigation with no origin and no referer", "cross-site", "", nil, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/upload", nil)
			if tc.fetchSite != "" {
				req.Header.Set("Sec-Fetch-Site", tc.fetchSite)
			}
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			for _, h := range tc.headers {
				req.Header.Set(h, "x")
			}
			if got := middleware.StrictReferrerCheck(req, site, tc.headers); got != tc.want {
				t.Fatalf("strictReferrerCheck = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestKeysMatch(t *testing.T) {
	cases := []struct {
		presented, stored string
		want              bool
	}{
		{"k", "k", true},
		{"k", "K", false},
		{"k", "kk", false},
		{"", "", false}, // no key is never a match for a file that has none
		{"k", "", false},
		{"", "k", false},
	}
	for _, tc := range cases {
		if got := keysMatch(tc.presented, tc.stored); got != tc.want {
			t.Errorf("keysMatch(%q, %q) = %v, want %v", tc.presented, tc.stored, got, tc.want)
		}
	}
}
