package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/andreimarcu/linx-server/expiry"
)

func routeRequest(h http.Handler, method, target string, body io.Reader, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, body)
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func routeUpload(t *testing.T, h http.Handler, name, content string) {
	t.Helper()

	w := routeRequest(h, "PUT", "/upload/"+name, strings.NewReader(content), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT /upload/%s = %d, want 200 (body: %q)", name, w.Code, w.Body.String())
	}
}

func TestRedirectRoutes(t *testing.T) {
	setupTestConfig(t)
	h := setup()

	cases := []struct {
		target   string
		location string
	}{
		{"/paste", "/paste/"},
		{"/API", "/API/"},
	}

	for _, tc := range cases {
		t.Run(tc.target, func(t *testing.T) {
			w := routeRequest(h, "GET", tc.target, nil, nil)
			if w.Code != http.StatusMovedPermanently {
				t.Fatalf("GET %s = %d, want 301", tc.target, w.Code)
			}
			if got := w.Header().Get("Location"); got != tc.location {
				t.Fatalf("Location = %q, want %q", got, tc.location)
			}
		})
	}
}

func TestOptionsKnownRouteIs405WithAllow(t *testing.T) {
	setupTestConfig(t)
	h := setup()

	for _, target := range []string{"/", "/paste/", "/API/"} {
		t.Run(target, func(t *testing.T) {
			w := routeRequest(h, "OPTIONS", target, nil, nil)
			if w.Code != http.StatusMethodNotAllowed {
				t.Fatalf("OPTIONS %s = %d, want 405", target, w.Code)
			}
			allow := w.Header().Get("Allow")
			if allow == "" {
				t.Fatalf("OPTIONS %s did not set Allow", target)
			}
			if !strings.Contains(allow, "GET") {
				t.Fatalf("Allow = %q, want it to contain GET", allow)
			}
		})
	}
}

func TestPostToGetOnlyRouteIs405(t *testing.T) {
	setupTestConfig(t)
	h := setup()

	w := routeRequest(h, "POST", "/paste/", nil, nil)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /paste/ = %d, want 405", w.Code)
	}
	if !strings.Contains(w.Header().Get("Allow"), "GET") {
		t.Fatalf("Allow = %q, want it to contain GET", w.Header().Get("Allow"))
	}
}

func TestUnknownPathRendersSite404(t *testing.T) {
	setupTestConfig(t)
	h := setup()

	w := routeRequest(h, "GET", "/url/should/not/exist", nil, nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("GET unknown path = %d, want 404", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"status":404`) {
		t.Fatalf("body does not render the site 404 state: %q", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "404 Not Found") {
		t.Fatalf("body does not render the site 404 page: %q", w.Body.String())
	}
}

// An address that no method serves is not found, whatever the method asks
// for: ServeMux alone would answer 405, because its own 404 page is a GET
// pattern.
func TestUnknownPathIs404ForEveryMethod(t *testing.T) {
	setupTestConfig(t)
	h := setup()

	for _, method := range []string{"POST", "PUT", "DELETE", "PATCH", "OPTIONS"} {
		t.Run(method, func(t *testing.T) {
			w := routeRequest(h, method, "/url/should/not/exist", nil, nil)
			if w.Code != http.StatusNotFound {
				t.Fatalf("%s of an unknown path = %d, want 404", method, w.Code)
			}
			if !strings.Contains(w.Body.String(), `"status":404`) {
				t.Fatalf("%s of an unknown path did not render the site 404 page: %q", method, w.Body.String())
			}
		})
	}
}

// A path another method does serve keeps ServeMux's answer: 405 with Allow.
func TestWrongMethodKeeps405(t *testing.T) {
	setupTestConfig(t)
	h := setup()

	cases := []struct {
		method, target string
	}{
		{"POST", "/"},
		{"OPTIONS", "/upload"},
		{"PATCH", "/upload"},
		{"TRACE", "/upload/"},
		{"DELETE", "/paste/"},
		{"POST", "/API/"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.target, func(t *testing.T) {
			w := routeRequest(h, tc.method, tc.target, nil, nil)
			if w.Code != http.StatusMethodNotAllowed {
				t.Fatalf("%s %s = %d, want 405", tc.method, tc.target, w.Code)
			}
			if w.Header().Get("Allow") == "" {
				t.Fatalf("%s %s: no Allow header on a 405", tc.method, tc.target)
			}
		})
	}
}

// A site under a path prefix: outside the prefix every method is not found.
func TestOutsideSitePrefixIs404ForEveryMethod(t *testing.T) {
	setupTestConfig(t)
	Config.SiteURL = "https://linx.example.org/prefix/"
	h := setup()

	for _, method := range []string{"GET", "POST", "DELETE"} {
		t.Run(method, func(t *testing.T) {
			w := routeRequest(h, method, "/elsewhere/file.txt", nil, nil)
			if w.Code != http.StatusNotFound {
				t.Fatalf("%s outside the site prefix = %d, want 404", method, w.Code)
			}
		})
	}
}

func TestInvalidNamesAnswer404(t *testing.T) {
	setupTestConfig(t)
	h := setup()

	// "/name." is a syntactically valid name, so it reaches storage and 404s
	// there. The others are rejected by the name guard or the dot-segment
	// guard before any backend lookup.
	targets := []string{
		"/BadName",
		"/name.",
		"/a%2Fb",
		"/%2e%2e",
		"/..",
		"/selif/BadName",
		"/selif/name.",
		"/selif/a%2Fb",
		"/selif/%2e%2e",
		"/selif/%20",
		"/selif//",
		"/BadName/torrent",
		"/name./torrent",
		"/a%2Fb/torrent",
		"/%20/torrent",
		"/%2e%2e/torrent",
	}

	for _, target := range targets {
		t.Run(target, func(t *testing.T) {
			w := routeRequest(h, "GET", target, nil, nil)
			if w.Code != http.StatusNotFound {
				t.Fatalf("GET %s = %d, want 404 (body: %q)", target, w.Code, w.Body.String())
			}
		})
	}
}

func TestSelifIndexWithoutNameIsUnauthorized(t *testing.T) {
	setupTestConfig(t)
	h := setup()

	for _, target := range []string{"/selif", "/selif/"} {
		t.Run(target, func(t *testing.T) {
			w := routeRequest(h, "GET", target, nil, nil)
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("GET %s = %d, want 401", target, w.Code)
			}
		})
	}
}

func TestStaticRootIs404(t *testing.T) {
	setupTestConfig(t)
	h := setup()

	w := routeRequest(h, "GET", "/static/", nil, nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("GET /static/ = %d, want 404", w.Code)
	}
}

func TestSitePathPrefixRouting(t *testing.T) {
	setupTestConfig(t)
	Config.SiteURL = "https://example.org/linx/"
	h := setup()

	if Config.SitePath != "/linx/" {
		t.Fatalf("sitePath = %q, want /linx/", Config.SitePath)
	}

	if w := routeRequest(h, "GET", "/linx/", nil, nil); w.Code != http.StatusOK {
		t.Fatalf("GET /linx/ = %d, want 200", w.Code)
	}
	if w := routeRequest(h, "GET", "/linx/paste/", nil, nil); w.Code != http.StatusOK {
		t.Fatalf("GET /linx/paste/ = %d, want 200", w.Code)
	}

	w := routeRequest(h, "PUT", "/linx/upload/prefixfile.txt", strings.NewReader("prefix content"), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT /linx/upload/prefixfile.txt = %d, want 200 (body: %q)", w.Code, w.Body.String())
	}

	w = routeRequest(h, "GET", "/linx/selif/prefixfile.txt", nil, nil)
	if w.Code != http.StatusOK || w.Body.String() != "prefix content" {
		t.Fatalf("GET /linx/selif/prefixfile.txt = %d %q, want 200 with the file body", w.Code, w.Body.String())
	}
	if w := routeRequest(h, "GET", "/linx/selif/", nil, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("GET /linx/selif/ = %d, want 401", w.Code)
	}

	for _, target := range []string{"/", "/paste/", "/prefixfile.txt", "/linx/does-not-exist"} {
		t.Run("outside or unknown "+target, func(t *testing.T) {
			w := routeRequest(h, "GET", target, nil, nil)
			if w.Code != http.StatusNotFound {
				t.Fatalf("GET %s = %d, want 404", target, w.Code)
			}
		})
	}
}

func TestFaviconAndRobotsHaveEtag(t *testing.T) {
	setupTestConfig(t)
	h := setup()

	// The icon the shell names is favicon.svg; the old favicon.ico is gone.
	for _, target := range []string{"/favicon.svg", "/robots.txt"} {
		t.Run(target, func(t *testing.T) {
			w := routeRequest(h, "GET", target, nil, nil)
			if w.Code != http.StatusOK {
				t.Fatalf("GET %s = %d, want 200", target, w.Code)
			}
			if w.Header().Get("Etag") == "" {
				t.Fatalf("GET %s did not set an Etag", target)
			}
			if w.Body.Len() == 0 {
				t.Fatalf("GET %s returned an empty body", target)
			}
		})
	}

	if w := routeRequest(h, "GET", "/favicon.ico", nil, nil); w.Code != http.StatusNotFound {
		t.Fatalf("GET /favicon.ico = %d, want 404 (the old icon route is gone)", w.Code)
	}
}

func TestOtherMethodsOnUploadAreRefused(t *testing.T) {
	setupTestConfig(t)
	h := setup()

	for _, method := range []string{"OPTIONS", "PATCH", "TRACE"} {
		t.Run(method, func(t *testing.T) {
			w := routeRequest(h, method, "/upload", nil, nil)
			if w.Code != http.StatusMethodNotAllowed {
				t.Fatalf("%s /upload = %d, want 405", method, w.Code)
			}
		})
	}

	// HEAD matches the GET name route, so it is answered like a missing file.
	if w := routeRequest(h, "HEAD", "/upload", nil, nil); w.Code != http.StatusNotFound {
		t.Fatalf("HEAD /upload = %d, want 404", w.Code)
	}

	// DELETE /upload matches the delete route and is answered as a missing
	// file, exactly like DELETE of any other non-existent name.
	if w := routeRequest(h, "DELETE", "/upload", nil, nil); w.Code != http.StatusNotFound {
		t.Fatalf("DELETE /upload = %d, want 404", w.Code)
	}
}

func TestTorrentRoute(t *testing.T) {
	setupTestConfig(t)
	h := setup()

	routeUpload(t, h, "torrentme.txt", "torrent content")

	w := routeRequest(h, "GET", "/torrentme.txt/torrent", nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /torrentme.txt/torrent = %d, want 200 (body: %q)", w.Code, w.Body.String())
	}
	if disposition := w.Header().Get("Content-Disposition"); !strings.Contains(disposition, "torrentme.txt.torrent") {
		t.Fatalf("Content-Disposition = %q, want the .torrent attachment", disposition)
	}
	if w.Body.Len() == 0 {
		t.Fatal("torrent route returned an empty body")
	}

	// The path names a route, so a method it does not answer is refused with
	// 405 rather than reported as a missing page.
	if w := routeRequest(h, "POST", "/torrentme.txt/torrent", nil, nil); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /torrentme.txt/torrent = %d, want 405", w.Code)
	}

	// The direct-file route won this path before the torrent route in the old
	// router and must keep winning: /selif/torrent serves the file "torrent".
	if _, err := storageBackend.Put("torrent", strings.NewReader("direct torrent name"), expiry.NeverExpire, "delete", ""); err != nil {
		t.Fatalf("could not store the file named torrent: %v", err)
	}
	w = routeRequest(h, "GET", "/selif/torrent", nil, nil)
	if w.Code != http.StatusOK || w.Body.String() != "direct torrent name" {
		t.Fatalf("GET /selif/torrent = %d %q, want the direct file", w.Code, w.Body.String())
	}

	// The paste and API subtrees were registered before the torrent route and
	// still own these ambiguous paths.
	if w := routeRequest(h, "GET", "/paste/torrent", nil, nil); w.Code != http.StatusOK {
		t.Fatalf("GET /paste/torrent = %d, want the paste page", w.Code)
	}
	if w := routeRequest(h, "GET", "/API/torrent", nil, nil); w.Code != http.StatusOK {
		t.Fatalf("GET /API/torrent = %d, want the API page", w.Code)
	}
	if w := routeRequest(h, "GET", "/static/torrent", nil, nil); w.Code != http.StatusNotFound {
		t.Fatalf("GET /static/torrent = %d, want the site's 404", w.Code)
	}
}

func TestRemoteUploadSubtreeWinsOverTorrentSuffix(t *testing.T) {
	setupTestConfig(t)
	Config.RemoteUploads = true
	h := setup()

	// No url parameter: uploadRemote redirects to the index. What matters is
	// that the request reached uploadRemote and not the torrent handler.
	w := routeRequest(h, "GET", "/upload/torrent", nil, nil)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("GET /upload/torrent = %d, want 303 from the remote-upload route (body: %q)", w.Code, w.Body.String())
	}
}

func TestPutUploadRejectsContentLengthAboveMaxBeforeReading(t *testing.T) {
	setupTestConfig(t)
	Config.MaxSize = 2
	h := setup()

	body := &countingReader{reader: strings.NewReader("File too big")}
	req := httptest.NewRequest("PUT", "/upload/too-big.txt", body)
	req.ContentLength = int64(len("File too big"))

	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("PUT over Content-Length limit = %d, want 400 (body: %q)", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), FileTooLargeError.Error()) {
		t.Fatalf("body = %q, want %q", w.Body.String(), FileTooLargeError.Error())
	}
	if body.reads != 0 {
		t.Fatalf("handler read the body %d times; Content-Length should reject it before any read", body.reads)
	}
}

type countingReader struct {
	reader io.Reader
	reads  int
}

func (r *countingReader) Read(p []byte) (int, error) {
	r.reads++
	return r.reader.Read(p)
}

func TestPutJSONResponseKeepsFields(t *testing.T) {
	setupTestConfig(t)
	h := setup()

	w := routeRequest(h, "PUT", "/upload/fields.txt", strings.NewReader("fields"), map[string]string{
		"Accept": "application/json",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("PUT JSON = %d, want 200 (body: %q)", w.Code, w.Body.String())
	}

	var response RespOkJSON
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	if response.Filename != "fields.txt" {
		t.Fatalf("filename = %q, want fields.txt", response.Filename)
	}
	for name, value := range map[string]string{
		"url":        response.Url,
		"delete_key": response.Delete_Key,
		"expiry":     response.Expiry,
		"size":       response.Size,
	} {
		if value == "" {
			t.Fatalf("JSON field %q is empty", name)
		}
	}
}
