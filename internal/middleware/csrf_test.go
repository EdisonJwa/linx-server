package middleware

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

const csrfTestSite = "http://linx.example.org/"

// The end-to-end remote-upload cases live in remote_test.go and the
// Sec-Fetch-Site cases in keys_test.go. These tests pin the remaining
// branches of strictReferrerCheck and the helpers it is built from.

func TestStrictReferrerCheckReferer(t *testing.T) {
	cases := []struct {
		name    string
		referer string
		want    bool
	}{
		{"same origin", "http://linx.example.org/upload", true},
		{"a deeper path", "http://linx.example.org/files/one", true},
		{"another host", "http://evil.example/upload", false},
		{"a different scheme", "https://linx.example.org/upload", false},
		{"a different port", "http://linx.example.org:8080/upload", false},
		{"a relative referer", "/upload", false},
		{"no referer", "", false},
		{"a malformed referer", "://bad", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/upload", nil)
			if tc.referer != "" {
				req.Header.Set("Referer", tc.referer)
			}
			if got := StrictReferrerCheck(req, csrfTestSite, nil); got != tc.want {
				t.Fatalf("StrictReferrerCheck(referer=%q) = %v, want %v", tc.referer, got, tc.want)
			}
		})
	}
}

func TestStrictReferrerCheckWhitelistSkipsReferer(t *testing.T) {
	whitelist := []string{"Linx-Delete-Key"}

	req := httptest.NewRequest(http.MethodPost, "/upload", nil)
	req.Header.Set("Referer", "http://evil.example/upload")
	req.Header.Set("Linx-Delete-Key", "k")
	if !StrictReferrerCheck(req, csrfTestSite, whitelist) {
		t.Fatal("a whitelisted header did not skip the referer check")
	}

	without := httptest.NewRequest(http.MethodPost, "/upload", nil)
	without.Header.Set("Referer", "http://evil.example/upload")
	if StrictReferrerCheck(without, csrfTestSite, whitelist) {
		t.Fatal("strictReferrerCheck allowed a cross-origin referer without a whitelisted header")
	}
}

func TestStrictReferrerCheckOriginWinsOverReferer(t *testing.T) {
	// A cross-origin Origin is refused even when a forged Referer matches.
	req := httptest.NewRequest(http.MethodPost, "/upload", nil)
	req.Header.Set("Origin", "http://evil.example")
	req.Header.Set("Referer", "http://linx.example.org/upload")
	if StrictReferrerCheck(req, csrfTestSite, nil) {
		t.Fatal("strictReferrerCheck trusted a matching referer over a cross-origin origin")
	}

	// A same-origin Origin passes even when the Referer points elsewhere.
	req = httptest.NewRequest(http.MethodPost, "/upload", nil)
	req.Header.Set("Origin", "http://linx.example.org")
	req.Header.Set("Referer", "http://evil.example/upload")
	if !StrictReferrerCheck(req, csrfTestSite, nil) {
		t.Fatal("strictReferrerCheck rejected a same-origin request because of its referer")
	}
}

func TestSameOrigin(t *testing.T) {
	site, err := url.Parse(csrfTestSite)
	if err != nil {
		t.Fatalf("parsing the test site: %v", err)
	}

	mustParse := func(raw string) *url.URL {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parsing %q: %v", raw, err)
		}
		return u
	}

	cases := []struct {
		name string
		u1   *url.URL
		want bool
	}{
		{"same origin", mustParse("http://linx.example.org"), true},
		{"same origin with a path", mustParse("http://linx.example.org/upload"), true},
		{"a different host", mustParse("http://evil.example"), false},
		{"a different scheme", mustParse("https://linx.example.org"), false},
		{"a different port", mustParse("http://linx.example.org:8080"), false},
		{"no scheme", mustParse("//linx.example.org"), false},
		{"no host", mustParse("http:"), false},
		{"nil", nil, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SameOrigin(tc.u1, site); got != tc.want {
				t.Fatalf("sameOrigin = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRemoteUploadOriginCheckBranches(t *testing.T) {
	cases := []struct {
		name    string
		headers map[string]string
		want    bool
	}{
		{"no browser headers", nil, false},
		{"no browser headers with X-Requested-With", map[string]string{"X-Requested-With": "linx"}, true},
		{"same-origin origin", map[string]string{"Origin": "http://linx.example.org"}, true},
		{"same-origin referer", map[string]string{"Referer": "http://linx.example.org/"}, true},
		{"cross-origin origin", map[string]string{"Origin": "http://evil.example"}, false},
		{"cross-origin referer", map[string]string{"Referer": "http://evil.example/"}, false},
		{"cross-origin referer with X-Requested-With", map[string]string{"Referer": "http://evil.example/", "X-Requested-With": "linx"}, false},
		{"cross-site fetch", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "http://linx.example.org"}, false},
		{"same-site fetch", map[string]string{"Sec-Fetch-Site": "same-site", "Origin": "http://linx.example.org"}, false},
		{"same-origin fetch", map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://linx.example.org"}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/remote/linx.example.org/file", nil)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			if got := RemoteUploadOriginCheck(req, csrfTestSite); got != tc.want {
				t.Fatalf("remoteUploadOriginCheck = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestHasExplicitHeader(t *testing.T) {
	headers := []string{"X-Requested-With", "Linx-Api-Key"}

	req := httptest.NewRequest(http.MethodPost, "/upload/remote", nil)
	if HasExplicitHeader(req, headers) {
		t.Fatal("a request with no headers reported an explicit header")
	}

	req.Header.Set("X-Requested-With", "")
	if HasExplicitHeader(req, headers) {
		t.Fatal("an empty explicit header was accepted")
	}

	req.Header.Set("X-Requested-With", "linx")
	if !HasExplicitHeader(req, headers) {
		t.Fatal("a non-empty explicit header was not seen")
	}
}

func TestIsCrossSiteRequest(t *testing.T) {
	cases := []struct {
		name    string
		headers map[string]string
		want    bool
	}{
		{"nothing said", nil, false},
		{"same-origin origin", map[string]string{"Origin": "http://linx.example.org"}, false},
		{"cross-origin origin", map[string]string{"Origin": "http://evil.example"}, true},
		{"same-origin referer", map[string]string{"Referer": "http://linx.example.org/upload"}, false},
		{"cross-origin referer", map[string]string{"Referer": "http://evil.example/upload"}, true},
		{"cross-site fetch", map[string]string{"Sec-Fetch-Site": "cross-site"}, true},
		{"same-site fetch", map[string]string{"Sec-Fetch-Site": "same-site"}, true},
		{"same-origin origin with cross-site fetch", map[string]string{
			"Origin":         "http://linx.example.org",
			"Sec-Fetch-Site": "cross-site",
		}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/upload/remote", nil)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			if got := IsCrossSiteRequest(req, csrfTestSite); got != tc.want {
				t.Fatalf("isCrossSiteRequest = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRemoteUploadRequestCheckExplicitHeaders(t *testing.T) {
	explicit := []string{"X-Requested-With", "Linx-Api-Key"}

	cases := []struct {
		name    string
		headers map[string]string
		want    bool
	}{
		{"no proof at all", nil, false},
		{"an explicit header only", map[string]string{"X-Requested-With": "linx"}, true},
		{"a credential header only", map[string]string{"Linx-Api-Key": "key"}, true},
		{"same-origin browser evidence", map[string]string{"Origin": "http://linx.example.org"}, true},
		{"cross-origin origin with explicit header", map[string]string{
			"Origin":           "http://evil.example",
			"X-Requested-With": "linx",
		}, false},
		{"cross-origin referer with explicit header", map[string]string{
			"Referer":          "http://evil.example/page",
			"X-Requested-With": "linx",
		}, false},
		{"cross-site fetch with explicit header", map[string]string{
			"Sec-Fetch-Site":   "cross-site",
			"X-Requested-With": "linx",
		}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/upload/remote", nil)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			if got := RemoteUploadRequestCheck(req, csrfTestSite, explicit); got != tc.want {
				t.Fatalf("remoteUploadRequestCheck = %v, want %v", got, tc.want)
			}
		})
	}
}
