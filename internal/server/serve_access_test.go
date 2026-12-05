package server

import (
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/andreimarcu/linx-server/internal/middleware"
)

func doAccessKeyRequest(t *testing.T, mux http.Handler, target string, headers map[string]string, cookies []*http.Cookie, overTLS bool) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest("GET", target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	if overTLS {
		req.TLS = &tls.ConnectionState{HandshakeComplete: true}
	}

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, cookie := range cookies {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

func TestProtectedPasswordCookieRoundTrip(t *testing.T) {
	serveTestConfig(t)
	mux := setup()
	const name = "private.txt"
	const password = "räksmörgås;\"\\"
	const content = "Protected review fixture"
	serveUpload(t, name, content, password)

	form := url.Values{accessKeyParamName: {password}}
	req := httptest.NewRequest(http.MethodPost, "/"+name, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("unlock = %d, Cache-Control %q", w.Code, w.Header().Get("Cache-Control"))
	}

	directPath := "/" + Config.SelifPath + name
	for _, cookie := range w.Result().Cookies() {
		if cookie.Path == directPath {
			download := doAccessKeyRequest(t, mux, directPath, nil, []*http.Cookie{cookie}, false)
			if download.Code != http.StatusOK || download.Body.String() != content || download.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatalf("protected download = %d, Cache-Control %q, body %q", download.Code, download.Header().Get("Cache-Control"), download.Body.String())
			}
			return
		}
	}
	t.Fatal("unlock did not issue a cookie for the direct download")
}

func TestAccessKeyCookieFlags(t *testing.T) {
	serveTestConfig(t)
	mux := setup()

	name := generateBarename() + ".txt"
	serveUpload(t, name, "protected content", "k1")

	cases := []struct {
		name       string
		headers    map[string]string
		overTLS    bool
		wantSecure bool
	}{
		{"plain http", map[string]string{accessKeyHeaderName: "k1"}, false, false},
		{"https via TLS", map[string]string{accessKeyHeaderName: "k1"}, true, true},
		{"https via proxy header", map[string]string{accessKeyHeaderName: "k1", "X-Forwarded-Proto": "https"}, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := doAccessKeyRequest(t, mux, "/"+name, tc.headers, nil, tc.overTLS)
			if w.Code != http.StatusOK {
				t.Fatalf("GET /%s = %d, want 200 (body: %q)", name, w.Code, w.Body.String())
			}

			cookies := w.Result().Cookies()
			if len(cookies) != 2 {
				t.Fatalf("got %d access-key cookies, want 2 (display and direct paths): %v", len(cookies), cookies)
			}

			for _, cookie := range cookies {
				if cookie.Name != accessKeyHeaderName {
					t.Fatalf("unexpected cookie %q", cookie.Name)
				}
				if cookie.Value != accessCookieValue("k1") {
					t.Fatalf("cookie value = %q, want the encoded access key", cookie.Value)
				}
				if !cookie.HttpOnly {
					t.Fatal("access-key cookie is not HttpOnly")
				}
				if cookie.SameSite != http.SameSiteLaxMode {
					t.Fatalf("access-key cookie SameSite = %v, want Lax", cookie.SameSite)
				}
				if cookie.Secure != tc.wantSecure {
					t.Fatalf("access-key cookie Secure = %v, want %v", cookie.Secure, tc.wantSecure)
				}
				if cookie.Path == "" {
					t.Fatal("access-key cookie has no path")
				}
				// host-only: no Domain attribute, so a sibling subdomain never receives the key
				if cookie.Domain != "" {
					t.Fatalf("access-key cookie domain = %q, want none (a host-only cookie)", cookie.Domain)
				}
			}

			// The cookie paths the direct route relies on must still be present.
			paths := map[string]bool{}
			for _, cookie := range cookies {
				paths[cookie.Path] = true
			}
			if !paths["/"+name] {
				t.Fatalf("missing display cookie path /%s: %v", name, paths)
			}
			if !paths["/"+Config.SelifPath+name] {
				t.Fatalf("missing direct cookie path /%s%s: %v", Config.SelifPath, name, paths)
			}
		})
	}
}

func TestAccessKeyCookieStillUnlocksDirectRoute(t *testing.T) {
	serveTestConfig(t)
	mux := setup()

	name := generateBarename() + ".txt"
	serveUpload(t, name, "protected content", "k1")

	// Unlock through the display route and keep the returned cookies.
	unlock := doAccessKeyRequest(t, mux, "/"+name, map[string]string{accessKeyHeaderName: "k1"}, nil, false)
	if unlock.Code != http.StatusOK {
		t.Fatalf("unlock = %d, want 200", unlock.Code)
	}
	cookies := unlock.Result().Cookies()

	// A same-site navigation to the direct route must be authorised by the
	// cookie alone.
	w := doAccessKeyRequest(t, mux, "/"+Config.SelifPath+name, nil, cookies, false)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /%s%s with the access cookie = %d, want 200 (body: %q)", Config.SelifPath, name, w.Code, w.Body.String())
	}
	if w.Body.String() != "protected content" {
		t.Fatalf("body = %q, want the stored content", w.Body.String())
	}

	// And so must the torrent route.
	w = doAccessKeyRequest(t, mux, "/"+name+"/torrent", nil, cookies, false)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /%s/torrent with the access cookie = %d, want 200", name, w.Code)
	}
}

func TestAccessKeyCookieClearedOnMismatch(t *testing.T) {
	serveTestConfig(t)
	mux := setup()

	name := generateBarename() + ".txt"
	serveUpload(t, name, "protected content", "k1")

	stale := []*http.Cookie{{Name: accessKeyHeaderName, Value: "wrong"}}
	w := doAccessKeyRequest(t, mux, "/"+name, nil, stale, false)
	if w.Code != http.StatusOK {
		// The display route renders the unlock form, which is a 200.
		t.Fatalf("GET /%s with a stale cookie = %d", name, w.Code)
	}

	cleared := findCookie(w.Result().Cookies(), accessKeyHeaderName)
	if cleared == nil {
		t.Fatal("a stale access cookie was not cleared")
	}
	if cleared.Value != "" {
		t.Fatalf("cleared cookie value = %q, want empty", cleared.Value)
	}
	if !cleared.Expires.Before(time.Now()) && cleared.MaxAge >= 0 {
		t.Fatalf("cleared cookie was not expired: Expires=%v MaxAge=%d", cleared.Expires, cleared.MaxAge)
	}
}

func TestAccessKeyJSONErrorHasNoCookie(t *testing.T) {
	serveTestConfig(t)
	mux := setup()

	name := generateBarename() + ".txt"
	serveUpload(t, name, "protected content", "k1")

	w := doAccessKeyRequest(t, mux, "/"+name, map[string]string{"Accept": "application/json"}, nil, false)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}

	var payload map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("body is not JSON: %v (%q)", err, w.Body.String())
	}
	if payload["error"] != errInvalidAccessKey.Error() {
		t.Fatalf("JSON error = %q, want %q", payload["error"], errInvalidAccessKey.Error())
	}
	if len(w.Result().Cookies()) != 0 {
		t.Fatalf("the JSON access error set cookies: %v", w.Result().Cookies())
	}
}

func TestSecurityHeadersOnEveryResponse(t *testing.T) {
	serveTestConfig(t)
	mux := setup()

	name := generateBarename() + ".txt"
	serveUpload(t, name, "open content", "")

	cases := []struct {
		name   string
		target string
	}{
		{"index", "/"},
		{"not found", "/url/should/not/exist"},
		{"missing file", "/" + generateBarename()},
		{"asset", "/assets/system.css"},
		{"display", "/" + name},
		{"direct", "/" + Config.SelifPath + "/" + name},
		{"torrent", "/" + name + "/torrent"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := doAccessKeyRequest(t, mux, tc.target, nil, nil, false)
			if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Fatalf("GET %s X-Content-Type-Options = %q, want nosniff (status %d)", tc.target, got, w.Code)
			}
		})
	}
}

func TestCSPMiddlewareSetsNosniff(t *testing.T) {
	handler := middleware.ContentSecurityPolicy(middleware.CSPOptions{
		Policy:         "default-src 'none';",
		ReferrerPolicy: "strict-origin-when-cross-origin",
		Frame:          "SAMEORIGIN",
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))

	if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := w.Header().Get("X-Frame-Options"); got != "SAMEORIGIN" {
		t.Fatalf("X-Frame-Options = %q, want SAMEORIGIN", got)
	}
	if got := w.Header().Get("Content-Security-Policy"); got != "default-src 'none';" {
		t.Fatalf("Content-Security-Policy = %q", got)
	}
}

func TestRequestIsHTTPS(t *testing.T) {
	cases := []struct {
		name    string
		request *http.Request
		want    bool
	}{
		{"nil request", nil, false},
		{"plain", httptest.NewRequest("GET", "/", nil), false},
		{"via TLS", func() *http.Request {
			r := httptest.NewRequest("GET", "/", nil)
			r.TLS = &tls.ConnectionState{}
			return r
		}(), true},
		{"via proxy header", func() *http.Request {
			r := httptest.NewRequest("GET", "/", nil)
			r.Header.Set("X-Forwarded-Proto", "https")
			return r
		}(), true},
		{"via proxy header list", func() *http.Request {
			r := httptest.NewRequest("GET", "/", nil)
			r.Header.Set("X-Forwarded-Proto", "http, https")
			return r
		}(), true},
		{"proxy says http", func() *http.Request {
			r := httptest.NewRequest("GET", "/", nil)
			r.Header.Set("X-Forwarded-Proto", "http")
			return r
		}(), false},
	}

	for _, tc := range cases {
		if got := requestIsHTTPS(tc.request); got != tc.want {
			t.Errorf("requestIsHTTPS(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestSetAccessKeyCookiePathsUnchanged(t *testing.T) {
	serveTestConfig(t)

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/", nil)
	setAccessKeyCookies(w, req, "abc.txt", "value", time.Unix(0, 0))

	cookies := w.Result().Cookies()
	if len(cookies) != 2 {
		t.Fatalf("got %d cookies, want 2: %v", len(cookies), cookies)
	}

	wantPaths := map[string]bool{
		"/abc.txt":                          false,
		"/" + Config.SelifPath + "/abc.txt": false,
	}
	for _, cookie := range cookies {
		if _, ok := wantPaths[cookie.Path]; !ok {
			t.Fatalf("unexpected cookie path %q (want %v)", cookie.Path, wantPaths)
		}
		wantPaths[cookie.Path] = true
		if cookie.Expires.Unix() != 0 {
			t.Fatalf("cookie expiry = %v, want the epoch", cookie.Expires)
		}
		if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode {
			t.Fatalf("cookie flags = HttpOnly:%v SameSite:%v", cookie.HttpOnly, cookie.SameSite)
		}
	}
	for path, seen := range wantPaths {
		if !seen {
			t.Fatalf("cookie path %q was not set", path)
		}
	}
}

func TestSetAccessKeyCookieSecureWithHTTPSSiteURL(t *testing.T) {
	serveTestConfig(t)
	Config.SiteURL = "https://linx.example.org/"

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/", nil)
	setAccessKeyCookies(w, req, "abc.txt", "value", time.Unix(0, 0))

	cookies := w.Result().Cookies()
	if len(cookies) != 2 {
		t.Fatalf("got %d cookies, want 2", len(cookies))
	}
	for _, cookie := range cookies {
		if !cookie.Secure {
			t.Fatal("an HTTPS siteURL did not mark the access-key cookie Secure")
		}
	}
}

func TestDisplayHandlerDoesNotLeakMetadataWithoutAccessKey(t *testing.T) {
	serveTestConfig(t)
	mux := setup()

	name := generateBarename() + ".txt"
	serveUpload(t, name, "secret body", "k1")

	w := doAccessKeyRequest(t, mux, "/"+name, nil, nil, false)
	body := w.Body.String()
	if strings.Contains(body, "secret body") {
		t.Fatal("the protected file content was rendered without the access key")
	}
	if strings.Contains(body, "sha256") {
		t.Fatalf("the protected file metadata was rendered without the access key: %q", body)
	}
	if !strings.Contains(body, "access_key") {
		t.Fatalf("the unlock form was not rendered: %q", body)
	}
}

// Compile-time guard that the fake backend still satisfies the interface the
// handlers rely on.
var _ backends.StorageBackend = (*serveFakeBackend)(nil)
