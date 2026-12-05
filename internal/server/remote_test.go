package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/andreimarcu/linx-server/internal/remote"
	"golang.org/x/crypto/scrypt"
)

// setupTestConfig installs a known-good Config for a test and restores the
// previous one when the test ends.
func setupTestConfig(t *testing.T) {
	t.Helper()

	oldConfig := Config
	// The custom pages are package state that setup() fills from
	// -custompagespath; a test that sets one must not leave its pages in the
	// navigation of every test after it.
	oldPages, oldNames := customPages, customPagesNames
	t.Cleanup(func() {
		Config = oldConfig
		customPages, customPagesNames = oldPages, oldNames
	})
	customPages = make(map[string]string)
	customPagesNames = make(map[string]string)

	Config.SiteURL = "http://linx.example.org/"
	Config.SitePath = "/"
	Config.SelifPath = "selif/"
	Config.FilesDir = t.TempDir()
	Config.MetaDir = t.TempDir()
	Config.SiteName = "linx"
	Config.MaxSize = 1 << 20
	Config.NoLogs = true
	Config.RemoteUploads = false
	Config.RemoteUploadsAllowPrivate = false
	Config.RemoteUploadTimeout = 0
	Config.BasicAuth = false
	Config.AuthFile = ""
	Config.RemoteAuthFile = ""
	Config.ForceRandomFilename = false
	Config.MaxExpiry = 0
	Config.CertFile = ""
	Config.CleanupEveryMinutes = 0
}

// writeAuthFile writes a single -authfile/-remoteauthfile entry for key.
func writeAuthFile(t *testing.T, key string) string {
	t.Helper()

	digest, err := scrypt.Key([]byte(key), []byte("linx-server"), 16384, 8, 1, 32)
	if err != nil {
		t.Fatal(err)
	}

	authFile := filepath.Join(t.TempDir(), "authkeys")
	if err := os.WriteFile(authFile, []byte(base64.StdEncoding.EncodeToString(digest)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return authFile
}

// roundTripFunc adapts a function to http.RoundTripper.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

// useRemoteTransport substitutes the outbound client used by uploadRemote.
func useRemoteTransport(t *testing.T, rt http.RoundTripper) {
	t.Helper()

	old := remote.Client
	remote.Client = func(bool) *http.Client {
		return &http.Client{Transport: rt}
	}
	t.Cleanup(func() {
		remote.Client = old
	})
}

// countRemoteFetches installs a transport that answers every request with body
// and counts the requests that reached it. Tests use it to prove that a
// refused request never contacted the remote address.
func countRemoteFetches(t *testing.T, body string) *atomic.Int32 {
	t.Helper()

	var hits atomic.Int32
	useRemoteTransport(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		hits.Add(1)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	}))
	return &hits
}

type trackingReadCloser struct {
	io.Reader
	closed int32
}

func (b *trackingReadCloser) Close() error {
	atomic.StoreInt32(&b.closed, 1)
	return nil
}

func (b *trackingReadCloser) wasClosed() bool {
	return atomic.LoadInt32(&b.closed) == 1
}

// failingPutBackend fails every storage write; it exercises the response-body
// cleanup on a storage error after a successful fetch.
type failingPutBackend struct {
	fakeStorageBackend
}

func (b *failingPutBackend) Put(key string, r io.Reader, expiry time.Time, deleteKey, accessKey string) (backends.Metadata, error) {
	return backends.Metadata{}, errors.New("storage failed")
}

func doRemoteGET(mux http.Handler, target string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

// doRemotePOST calls the handler directly: the POST route is owned by the
// router (server.go), and these tests pin the handler's own contract.
func doRemotePOST(form url.Values, headers map[string]string) *httptest.ResponseRecorder {
	return doRemotePOSTBody(form.Encode(), headers)
}

func doRemotePOSTBody(body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/upload/remote", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	uploadRemote(w, req)
	return w
}

// remoteTarget builds a GET /upload URL for the remote fixture.
func remoteTarget(rawURL string, extra url.Values) string {
	query := url.Values{"url": {rawURL}}
	for k, values := range extra {
		query[k] = values
	}
	return "/upload?" + query.Encode()
}

func TestRemoteFetchClosesResponseBody(t *testing.T) {
	cases := []struct {
		name         string
		path         string
		maxSize      int64
		body         string
		storageError bool
		wantCode     int
	}{
		{"success", "file.txt", 1024, "hello world", false, 303},
		{"size cap abort", "file.txt", 4, "0123456789", false, 500},
		{"blacklist abort", "robots.txt", 1024, "hello world", false, 500},
		{"storage error abort", "file.txt", 1024, "hello world", true, 500},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupTestConfig(t)
			Config.MaxSize = tc.maxSize
			Config.RemoteUploads = true
			mux := setup()

			if tc.storageError {
				oldBackend := storageBackend
				storageBackend = &failingPutBackend{}
				t.Cleanup(func() {
					storageBackend = oldBackend
				})
			}

			body := &trackingReadCloser{Reader: strings.NewReader(tc.body)}
			useRemoteTransport(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       body,
				}, nil
			}))

			w := doRemoteGET(mux, remoteTarget("http://remote.example/"+tc.path, nil), map[string]string{
				"X-Requested-With": "linx",
			})

			if w.Code != tc.wantCode {
				t.Fatalf("status code = %d, want %d (body: %s)", w.Code, tc.wantCode, w.Body.String())
			}
			if !body.wasClosed() {
				t.Fatal("the remote response body was not closed")
			}
		})
	}
}

func TestRemoteFetchHonoursTimeout(t *testing.T) {
	setupTestConfig(t)
	Config.RemoteUploads = true
	Config.RemoteUploadsAllowPrivate = true
	Config.RemoteUploadTimeout = 1
	mux := setup()

	stall := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer stall.Close()

	start := time.Now()
	w := doRemoteGET(mux, remoteTarget(stall.URL+"/file.txt", nil), map[string]string{
		"X-Requested-With": "linx",
	})
	elapsed := time.Since(start)

	if w.Code == 303 {
		t.Fatal("stalled remote fetch succeeded")
	}
	if elapsed > 3*time.Second {
		t.Fatalf("stalled remote fetch took %s, want it bounded by the 1s timeout", elapsed)
	}
	if !strings.Contains(w.Body.String(), "Could not retrieve URL") {
		t.Fatalf("unexpected error response: %s", w.Body.String())
	}
}

func TestRemoteRedirectToPrivateRefusedAtDial(t *testing.T) {
	setupTestConfig(t)

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://10.0.0.1/secret", http.StatusFound)
	}))
	defer redirector.Close()

	// The first hop is mapped to the loopback fixture by hand; every later
	// hop goes through the same dial policy the production client uses.
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		if host == "firsthop.example" {
			return (&net.Dialer{}).DialContext(ctx, "tcp", redirector.Listener.Addr().String())
		}
		if err := remote.DialControl(false)(ctx, network, address, nil); err != nil {
			return nil, err
		}
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}

	client := &http.Client{
		Transport:     &http.Transport{DialContext: dial},
		CheckRedirect: remote.NewClient(false).CheckRedirect,
	}

	u, err := remote.ValidateURL("http://firsthop.example/start", false)
	if err != nil {
		t.Fatalf("test URL was rejected: %v", err)
	}

	_, err = remote.Fetch(context.Background(), u, client)
	if err == nil {
		t.Fatal("redirect to a private address was followed")
	}
	if !strings.Contains(err.Error(), "refusing dial") {
		t.Fatalf("redirect to a private address was not refused at dial time: %v", err)
	}
}

func TestRemoteUploadAPIKeyGate(t *testing.T) {
	setupTestConfig(t)
	key := "remote-upload-api-key"
	Config.AuthFile = writeAuthFile(t, key)
	Config.RemoteUploads = true
	mux := setup()

	if w := doRemoteGET(mux, "/upload", nil); w.Code != 401 {
		t.Fatalf("GET /upload without a key = %d, want 401", w.Code)
	}
	if w := doRemoteGET(mux, "/upload", map[string]string{"Linx-Api-Key": "wrong"}); w.Code != 401 {
		t.Fatalf("GET /upload with a wrong key = %d, want 401", w.Code)
	}
	if w := doRemoteGET(mux, "/upload", map[string]string{"Linx-Api-Key": key}); w.Code != 303 {
		t.Fatalf("GET /upload with the key = %d, want 303", w.Code)
	}

	// The explicit key is enough for the CSRF gate even when the browser sends
	// no Origin or Referer, and the remote is only contacted afterwards.
	hits := countRemoteFetches(t, "remote body")
	if w := doRemoteGET(mux, remoteTarget("http://remote.example/file.txt", nil), map[string]string{
		"Linx-Api-Key": key,
	}); w.Code != 303 {
		t.Fatalf("GET /upload with the key = %d, want 303 (body: %s)", w.Code, w.Body.String())
	}
	if hits.Load() != 1 {
		t.Fatalf("the remote was fetched %d times, want 1", hits.Load())
	}

	// Plain reads stay open without the API key.
	filename := generateBarename()
	if w := doRemoteGET(mux, "/"+filename, nil); w.Code != 404 {
		t.Fatalf("GET /%s without a key = %d, want 404", filename, w.Code)
	}

	// With -basicauth the Basic password is not a substitute on the legacy
	// GET: the key must be explicit.
	Config.BasicAuth = true
	mux = setup()

	req := httptest.NewRequest(http.MethodGet, remoteTarget("http://remote.example/file.txt", nil), nil)
	req.SetBasicAuth("linx", key)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("GET /upload with only the Basic password = %d, want 401", rec.Code)
	}
}

func TestRemoteUploadKeyGate(t *testing.T) {
	setupTestConfig(t)
	key := "remote-fetch-key"
	Config.RemoteUploads = true
	Config.RemoteAuthFile = writeAuthFile(t, key)
	mux := setup()

	if w := doRemoteGET(mux, "/upload", nil); w.Code != 401 {
		t.Fatalf("GET /upload without a remote key = %d, want 401", w.Code)
	}

	// A key in the query string is refused explicitly instead of being read
	// (the old behavior) or silently ignored.
	if w := doRemoteGET(mux, "/upload?key="+url.QueryEscape(key), nil); w.Code != 400 {
		t.Fatalf("GET /upload with the key in the query = %d, want 400", w.Code)
	}

	if w := doRemoteGET(mux, "/upload", map[string]string{"Linx-Remote-Key": key}); w.Code != 303 {
		t.Fatalf("GET /upload with Linx-Remote-Key = %d, want 303", w.Code)
	}

	// HTTP Basic is not a remote-upload key on the legacy GET.
	req := httptest.NewRequest(http.MethodGet, "/upload", nil)
	req.SetBasicAuth("linx", key)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("GET /upload with the remote key as Basic password = %d, want 401", rec.Code)
	}
}

func TestRemoteUploadGETRequiresExplicitHeaderWithoutAuth(t *testing.T) {
	setupTestConfig(t)
	Config.RemoteUploads = true
	mux := setup()
	hits := countRemoteFetches(t, "remote body")

	target := remoteTarget("http://remote.example/file.txt", nil)

	if w := doRemoteGET(mux, target, nil); w.Code != 400 {
		t.Fatalf("GET without X-Requested-With = %d, want 400", w.Code)
	}
	if hits.Load() != 0 {
		t.Fatal("a request without an explicit header reached the remote")
	}

	w := doRemoteGET(mux, target, map[string]string{"X-Requested-With": "linx"})
	if w.Code != 303 {
		t.Fatalf("GET with X-Requested-With = %d, want 303 (body: %s)", w.Code, w.Body.String())
	}
	if hits.Load() != 1 {
		t.Fatalf("the remote was fetched %d times, want 1", hits.Load())
	}
}

func TestRemoteUploadOriginCheck(t *testing.T) {
	setupTestConfig(t)
	Config.RemoteUploads = true
	mux := setup()
	hits := countRemoteFetches(t, "remote body")

	cases := []struct {
		name      string
		origin    string
		referer   string
		fetchSite string
		explicit  bool
		want      int
	}{
		{"no headers", "", "", "", false, 400},
		{"explicit header only", "", "", "", true, 303},
		// The legacy GET needs X-Requested-With even when a browser names this
		// site, so an old page cannot trigger it with a plain navigation.
		{"same origin without explicit header", "http://linx.example.org", "", "", false, 400},
		{"same origin", "http://linx.example.org", "", "", true, 303},
		{"same origin with slash", Config.SiteURL, "", "", true, 303},
		{"same referer without explicit header", "", Config.SiteURL + "upload", "", false, 400},
		{"same referer", "", Config.SiteURL + "upload", "", true, 303},
		{"cross-site origin", "http://evil.example", "", "", true, 403},
		{"cross-site referer", "", "http://evil.example/page", "", true, 403},
		{"null origin", "null", "", "", true, 403},
		// What a browser states in Sec-Fetch-Site decides first: a link on
		// another page is a cross-site navigation even with no Origin and no Referer.
		{"cross-site navigation without a referer", "", "", "cross-site", true, 403},
		{"navigation from a sibling subdomain", "", "", "same-site", true, 403},
		{"cross-site against a same-site origin", "http://linx.example.org", "", "cross-site", true, 403},
		{"same-origin fetch", "", "", "same-origin", true, 303},
		{"address typed in the browser", "", "", "none", true, 303},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			headers := map[string]string{}
			if tc.origin != "" {
				headers["Origin"] = tc.origin
			}
			if tc.referer != "" {
				headers["Referer"] = tc.referer
			}
			if tc.fetchSite != "" {
				headers["Sec-Fetch-Site"] = tc.fetchSite
			}
			if tc.explicit {
				headers["X-Requested-With"] = "linx"
			}
			w := doRemoteGET(mux, remoteTarget("http://remote.example/file.txt", nil), headers)
			if w.Code != tc.want {
				t.Fatalf("status code = %d, want %d (body: %s)", w.Code, tc.want, w.Body.String())
			}
			if tc.want != 303 && hits.Load() != 0 {
				t.Fatalf("a refused request reached the remote %d times", hits.Load())
			}
			if tc.want == 303 {
				if hits.Load() != 1 {
					t.Fatalf("the remote was fetched %d times, want 1", hits.Load())
				}
				hits.Store(0)
			}
		})
	}
}

func TestRemoteUploadLegacyGETRedirectWithoutURL(t *testing.T) {
	setupTestConfig(t)
	Config.RemoteUploads = true
	mux := setup()

	if w := doRemoteGET(mux, "/upload", nil); w.Code != 303 {
		t.Fatalf("GET /upload without a URL = %d, want 303", w.Code)
	}
	if w := doRemoteGET(mux, "/upload/", map[string]string{"Origin": "http://evil.example"}); w.Code != 303 {
		t.Fatalf("GET /upload/ without a URL = %d, want 303", w.Code)
	}
}

func TestRemoteUploadQuerySecretsRefused(t *testing.T) {
	setupTestConfig(t)
	Config.RemoteUploads = true
	mux := setup()
	hits := countRemoteFetches(t, "remote body")

	secretParams := []string{"key", "api_key", "apikey", "accesskey", "access_key", "deletekey", "delete_key", "Linx-Access-Key"}
	for _, param := range secretParams {
		t.Run("GET "+param, func(t *testing.T) {
			target := remoteTarget("http://remote.example/file.txt", url.Values{param: {"a-secret-value"}})
			w := doRemoteGET(mux, target, map[string]string{"X-Requested-With": "linx"})
			if w.Code != 400 {
				t.Fatalf("GET with %s in the query = %d, want 400", param, w.Code)
			}
			if hits.Load() != 0 {
				t.Fatal("a request with a query secret reached the remote")
			}
		})

		t.Run("POST "+param, func(t *testing.T) {
			target := "/upload/remote?" + url.Values{param: {"a-secret-value"}}.Encode()
			req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(url.Values{
				"url": {"http://remote.example/file.txt"},
			}.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("X-Requested-With", "linx")
			w := httptest.NewRecorder()
			uploadRemote(w, req)
			if w.Code != 400 {
				t.Fatalf("POST with %s in the query = %d, want 400", param, w.Code)
			}
			if hits.Load() != 0 {
				t.Fatal("a request with a query secret reached the remote")
			}
		})
	}
}

func TestRemoteUploadPOSTThroughRouter(t *testing.T) {
	setupTestConfig(t)
	Config.RemoteUploads = true
	mux := setup()
	hits := countRemoteFetches(t, "hello remote")

	form := url.Values{
		"url":    {"http://remote.example/file.txt"},
		"expiry": {"60"},
	}
	req := httptest.NewRequest(http.MethodPost, "/upload/remote", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Requested-With", "linx")
	req.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("POST /upload/remote through the router = %d, want 200 (body: %s)", w.Code, w.Body.String())
	}
	if hits.Load() != 1 {
		t.Fatalf("the remote was fetched %d times, want 1", hits.Load())
	}
}

func TestRemoteUploadPOSTRequiresExplicitHeader(t *testing.T) {
	setupTestConfig(t)
	Config.RemoteUploads = true
	_ = setup()
	hits := countRemoteFetches(t, "remote body")

	form := url.Values{"url": {"http://remote.example/file.txt"}}

	if w := doRemotePOST(form, nil); w.Code != 400 {
		t.Fatalf("POST without an explicit header = %d, want 400", w.Code)
	}
	if hits.Load() != 0 {
		t.Fatal("a POST without an explicit header reached the remote")
	}

	if w := doRemotePOST(form, map[string]string{"Origin": "http://linx.example.org"}); w.Code != 400 {
		t.Fatalf("POST with only Origin = %d, want 400", w.Code)
	}
	if hits.Load() != 0 {
		t.Fatal("a POST without an explicit header reached the remote")
	}

	// A credential header is also explicit proof, for an API client that
	// already carries one.
	w := doRemotePOST(form, map[string]string{"Linx-Access-Key": "header-access-key"})
	if w.Code != 303 {
		t.Fatalf("POST with only Linx-Access-Key = %d, want 303 (body: %s)", w.Code, w.Body.String())
	}
	if hits.Load() != 1 {
		t.Fatalf("the remote was fetched %d times, want 1", hits.Load())
	}
}

func TestRemoteUploadPOSTRefusesCrossSiteRequests(t *testing.T) {
	setupTestConfig(t)
	Config.RemoteUploads = true
	_ = setup()
	hits := countRemoteFetches(t, "remote body")

	cases := []struct {
		name    string
		headers map[string]string
	}{
		{"cross-origin", map[string]string{"X-Requested-With": "linx", "Origin": "http://evil.example"}},
		{"cross-site fetch", map[string]string{"X-Requested-With": "linx", "Sec-Fetch-Site": "cross-site"}},
		{"sibling site fetch", map[string]string{"X-Requested-With": "linx", "Sec-Fetch-Site": "same-site"}},
		{"cross-origin referer", map[string]string{"X-Requested-With": "linx", "Referer": "http://evil.example/page"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := doRemotePOST(url.Values{"url": {"http://remote.example/file.txt"}}, tc.headers)
			if w.Code != 400 {
				t.Fatalf("POST = %d, want 400 (body: %s)", w.Code, w.Body.String())
			}
			if hits.Load() != 0 {
				t.Fatal("a refused POST reached the remote")
			}
		})
	}
}

func TestRemoteUploadPOSTBoundsForm(t *testing.T) {
	setupTestConfig(t)
	Config.RemoteUploads = true
	_ = setup()
	hits := countRemoteFetches(t, "remote body")

	body := "url=" + url.QueryEscape("http://remote.example/file.txt") +
		"&access_key=" + strings.Repeat("a", maxRemoteUploadFormBody)
	w := doRemotePOSTBody(body, map[string]string{"X-Requested-With": "linx"})
	if w.Code != 400 {
		t.Fatalf("POST with an oversized form = %d, want 400", w.Code)
	}
	if hits.Load() != 0 {
		t.Fatal("an oversized form reached the remote")
	}
}

func TestRemoteUploadPOSTStoresFormFields(t *testing.T) {
	setupTestConfig(t)
	Config.RemoteUploads = true
	_ = setup()
	hits := countRemoteFetches(t, "hello remote")

	w := doRemotePOST(url.Values{
		"url":        {"http://remote.example/file.txt"},
		"expiry":     {"60"},
		"access_key": {"form-access-key"},
	}, map[string]string{
		"X-Requested-With": "linx",
		"Accept":           "application/json",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("POST /upload/remote = %d, want 200 (body: %s)", w.Code, w.Body.String())
	}
	if hits.Load() != 1 {
		t.Fatalf("the remote was fetched %d times, want 1", hits.Load())
	}

	var got struct {
		URL       string `json:"url"`
		Filename  string `json:"filename"`
		DeleteKey string `json:"delete_key"`
		AccessKey string `json:"access_key"`
		Expiry    string `json:"expiry"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response is not JSON: %v (%s)", err, w.Body.String())
	}
	if got.Filename != "file.txt" {
		t.Fatalf("filename = %q, want file.txt", got.Filename)
	}
	if got.DeleteKey == "" {
		t.Fatal("the response has no generated delete key")
	}
	if got.AccessKey != "form-access-key" {
		t.Fatalf("access_key = %q, want the form value", got.AccessKey)
	}
	if got.Expiry == "0" {
		t.Fatal("expiry was not applied")
	}

	if _, err := os.Stat(filepath.Join(Config.FilesDir, "file.txt")); err != nil {
		t.Fatalf("the fetched file was not stored: %v", err)
	}
}

func TestRemoteUploadPOSTHonoursKeyHeaders(t *testing.T) {
	setupTestConfig(t)
	Config.RemoteUploads = true
	_ = setup()
	hits := countRemoteFetches(t, "hello remote")

	w := doRemotePOST(url.Values{
		"url":       {"http://remote.example/name.txt"},
		"randomize": {"yes"},
	}, map[string]string{
		"X-Requested-With": "linx",
		"Linx-Access-Key":  "header-access-key",
		"Linx-Delete-Key":  "header-delete-key",
		"Accept":           "application/json",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("POST /upload/remote = %d, want 200 (body: %s)", w.Code, w.Body.String())
	}
	if hits.Load() != 1 {
		t.Fatalf("the remote was fetched %d times, want 1", hits.Load())
	}

	var got struct {
		Filename  string `json:"filename"`
		DeleteKey string `json:"delete_key"`
		AccessKey string `json:"access_key"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response is not JSON: %v (%s)", err, w.Body.String())
	}
	if got.DeleteKey != "header-delete-key" {
		t.Fatalf("delete_key = %q, want the header value", got.DeleteKey)
	}
	if got.AccessKey != "header-access-key" {
		t.Fatalf("access_key = %q, want the header value", got.AccessKey)
	}
	if got.Filename == "name.txt" {
		t.Fatalf("filename = %q, want a randomized name", got.Filename)
	}
}

func TestRemoteUploadPOSTDirectURLRedirects(t *testing.T) {
	setupTestConfig(t)
	Config.RemoteUploads = true
	_ = setup()
	_ = countRemoteFetches(t, "hello remote")

	w := doRemotePOST(url.Values{
		"url":        {"http://remote.example/file.txt"},
		"direct_url": {"yes"},
	}, map[string]string{"X-Requested-With": "linx"})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("POST /upload/remote = %d, want 303 (body: %s)", w.Code, w.Body.String())
	}
	if want := Config.SitePath + Config.SelifPath + "file.txt"; w.Header().Get("Location") != want {
		t.Fatalf("Location = %q, want %q", w.Header().Get("Location"), want)
	}
}

func TestRemoteUploadGETHonoursKeyHeaders(t *testing.T) {
	setupTestConfig(t)
	Config.RemoteUploads = true
	mux := setup()
	hits := countRemoteFetches(t, "hello remote")

	w := doRemoteGET(mux, remoteTarget("http://remote.example/file.txt", nil), map[string]string{
		"X-Requested-With": "linx",
		"Linx-Access-Key":  "header-access-key",
		"Linx-Delete-Key":  "header-delete-key",
		"Accept":           "application/json",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("GET /upload with key headers = %d, want 200 (body: %s)", w.Code, w.Body.String())
	}
	if hits.Load() != 1 {
		t.Fatalf("the remote was fetched %d times, want 1", hits.Load())
	}

	var got struct {
		DeleteKey string `json:"delete_key"`
		AccessKey string `json:"access_key"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response is not JSON: %v (%s)", err, w.Body.String())
	}
	if got.DeleteKey != "header-delete-key" {
		t.Fatalf("delete_key = %q, want the header value", got.DeleteKey)
	}
	if got.AccessKey != "header-access-key" {
		t.Fatalf("access_key = %q, want the header value", got.AccessKey)
	}
}

func TestRemoteUploadPOSTCredentials(t *testing.T) {
	setupTestConfig(t)
	key := "remote-post-api-key"
	Config.AuthFile = writeAuthFile(t, key)
	Config.RemoteUploads = true
	_ = setup()
	hits := countRemoteFetches(t, "hello remote")

	form := url.Values{"url": {"http://remote.example/file.txt"}}
	explicit := map[string]string{"X-Requested-With": "linx"}

	if w := doRemotePOST(form, explicit); w.Code != 401 {
		t.Fatalf("POST without an API key = %d, want 401", w.Code)
	}
	if hits.Load() != 0 {
		t.Fatal("a POST without an API key reached the remote")
	}

	headers := map[string]string{"X-Requested-With": "linx", "Linx-Api-Key": "wrong"}
	if w := doRemotePOST(form, headers); w.Code != 401 {
		t.Fatalf("POST with a wrong API key = %d, want 401", w.Code)
	}
	if hits.Load() != 0 {
		t.Fatal("a POST with a wrong API key reached the remote")
	}

	headers["Linx-Api-Key"] = key
	if w := doRemotePOST(form, headers); w.Code != 303 {
		t.Fatalf("POST with the API key = %d, want 303 (body: %s)", w.Code, w.Body.String())
	}
	if hits.Load() != 1 {
		t.Fatalf("the remote was fetched %d times, want 1", hits.Load())
	}
}

func TestRemoteUploadPOSTRemoteKey(t *testing.T) {
	setupTestConfig(t)
	key := "remote-post-remote-key"
	Config.RemoteUploads = true
	Config.RemoteAuthFile = writeAuthFile(t, key)
	_ = setup()
	hits := countRemoteFetches(t, "hello remote")

	form := url.Values{"url": {"http://remote.example/file.txt"}}

	if w := doRemotePOST(form, map[string]string{"X-Requested-With": "linx"}); w.Code != 401 {
		t.Fatalf("POST without a remote key = %d, want 401", w.Code)
	}
	if hits.Load() != 0 {
		t.Fatal("a POST without a remote key reached the remote")
	}

	w := doRemotePOST(form, map[string]string{
		"X-Requested-With": "linx",
		"Linx-Remote-Key":  key,
	})
	if w.Code != 303 {
		t.Fatalf("POST with the remote key = %d, want 303 (body: %s)", w.Code, w.Body.String())
	}
	if hits.Load() != 1 {
		t.Fatalf("the remote was fetched %d times, want 1", hits.Load())
	}
}

func TestRemoteUploadValidatesBeforeFetch(t *testing.T) {
	setupTestConfig(t)
	Config.RemoteUploads = true
	mux := setup()
	hits := countRemoteFetches(t, "remote body")

	// A malformed or unsupported URL is refused before any connection.
	for _, raw := range []string{"ftp://remote.example/file.txt", "http:///no-host", "://bad"} {
		w := doRemoteGET(mux, remoteTarget(raw, nil), map[string]string{"X-Requested-With": "linx"})
		if w.Code != 400 {
			t.Fatalf("GET with URL %q = %d, want 400", raw, w.Code)
		}
		if hits.Load() != 0 {
			t.Fatalf("the remote was contacted for URL %q", raw)
		}
	}

	// A key too short for the server's own rule is a client error before the
	// fetch, not after the remote file has already arrived.
	w := doRemoteGET(mux, remoteTarget("http://remote.example/file.txt", nil), map[string]string{
		"X-Requested-With": "linx",
		"Linx-Access-Key":  "short",
	})
	if w.Code != 400 {
		t.Fatalf("GET with a short access key = %d, want 400", w.Code)
	}
	if hits.Load() != 0 {
		t.Fatal("a request with a short access key reached the remote")
	}
}

// An error page is not the file that was asked for: only a success status is
// stored, and a size the remote announces over the limit ends the fetch at once.
func TestRemoteUploadStoresOnlySuccessfulResponses(t *testing.T) {
	setupTestConfig(t)
	Config.RemoteUploads = true
	Config.RemoteUploadsAllowPrivate = true

	var hits atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/missing":
			http.NotFound(w, r)
		case "/big":
			w.Header().Set("Content-Length", strconv.FormatInt(Config.MaxSize+1, 10))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("x"))
		default:
			_, _ = w.Write([]byte("the file"))
		}
	}))
	defer remote.Close()

	mux := setup()

	// The JSON answer spares this test the HTML error page, which needs the
	// template set the server loads at start-up.
	jsonHeaders := map[string]string{
		"Accept":           "application/json",
		"X-Requested-With": "linx",
	}
	for _, path := range []string{"/missing", "/big"} {
		before := hits.Load()
		w := doRemoteGET(mux, remoteTarget(remote.URL+path, nil), jsonHeaders)
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("GET /upload?url=%s = %d, want 500 (%s)", path, w.Code, w.Body.String())
		}
		if hits.Load() != before+1 {
			t.Fatalf("the remote was not asked for %s", path)
		}
		files, err := os.ReadDir(Config.FilesDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(files) != 0 {
			t.Fatalf("a %s answer was stored as a file: %v", path, files)
		}
	}

	if w := doRemoteGET(mux, remoteTarget(remote.URL+"/file.txt", nil), map[string]string{"X-Requested-With": "linx"}); w.Code != http.StatusSeeOther {
		t.Fatalf("GET /upload?url=<a 200 answer> = %d, want 303", w.Code)
	}
}
