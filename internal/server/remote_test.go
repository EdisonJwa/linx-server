package server

import (
	"context"
	"encoding/base64"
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

			w := httptest.NewRecorder()
			req := httptest.NewRequest("GET", "/upload?url=http://remote.example/"+tc.path, nil)
			mux.ServeHTTP(w, req)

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
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/upload?url="+url.QueryEscape(stall.URL+"/file.txt"), nil)
	mux.ServeHTTP(w, req)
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

func doRemoteUploadRequest(mux http.Handler, target string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

func TestRemoteUploadAPIKeyGate(t *testing.T) {
	setupTestConfig(t)
	key := "remote-upload-api-key"
	Config.AuthFile = writeAuthFile(t, key)
	Config.RemoteUploads = true
	mux := setup()

	if w := doRemoteUploadRequest(mux, "/upload", nil); w.Code != 401 {
		t.Fatalf("GET /upload without a key = %d, want 401", w.Code)
	}
	if w := doRemoteUploadRequest(mux, "/upload", map[string]string{"Linx-Api-Key": "wrong"}); w.Code != 401 {
		t.Fatalf("GET /upload with a wrong key = %d, want 401", w.Code)
	}
	if w := doRemoteUploadRequest(mux, "/upload", map[string]string{"Linx-Api-Key": key}); w.Code != 303 {
		t.Fatalf("GET /upload with the key = %d, want 303", w.Code)
	}

	// Plain reads stay open without the API key.
	filename := generateBarename()
	if w := doRemoteUploadRequest(mux, "/"+filename, nil); w.Code != 404 {
		t.Fatalf("GET /%s without a key = %d, want 404", filename, w.Code)
	}

	// With -basicauth the challenge is sent and the Basic password is accepted.
	Config.BasicAuth = true
	mux = setup()

	w := doRemoteUploadRequest(mux, "/upload", nil)
	if w.Code != 401 {
		t.Fatalf("GET /upload without credentials = %d, want 401", w.Code)
	}
	if got := w.Header().Get("WWW-Authenticate"); !strings.HasPrefix(got, "Basic") {
		t.Fatalf("WWW-Authenticate = %q, want a Basic challenge", got)
	}

	req := httptest.NewRequest("GET", "/upload", nil)
	req.SetBasicAuth("linx", key)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 303 {
		t.Fatalf("GET /upload with the Basic password = %d, want 303", rec.Code)
	}
}

func TestRemoteUploadKeyGate(t *testing.T) {
	setupTestConfig(t)
	key := "remote-fetch-key"
	Config.RemoteUploads = true
	Config.RemoteAuthFile = writeAuthFile(t, key)
	mux := setup()

	if w := doRemoteUploadRequest(mux, "/upload", nil); w.Code != 401 {
		t.Fatalf("GET /upload without a remote key = %d, want 401", w.Code)
	}

	// The key must no longer be accepted from the query string.
	if w := doRemoteUploadRequest(mux, "/upload?key="+url.QueryEscape(key), nil); w.Code != 401 {
		t.Fatalf("GET /upload with the key in the query = %d, want 401", w.Code)
	}

	if w := doRemoteUploadRequest(mux, "/upload", map[string]string{"Linx-Remote-Key": key}); w.Code != 303 {
		t.Fatalf("GET /upload with Linx-Remote-Key = %d, want 303", w.Code)
	}
}

func TestRemoteUploadOriginCheck(t *testing.T) {
	setupTestConfig(t)
	Config.RemoteUploads = true
	mux := setup()

	cases := []struct {
		name      string
		origin    string
		referer   string
		fetchSite string
		want      int
	}{
		{"no browser headers", "", "", "", 303},
		{"same origin", "http://linx.example.org", "", "", 303},
		{"same origin with slash", Config.SiteURL, "", "", 303},
		{"same referer", "", Config.SiteURL + "upload", "", 303},
		{"cross-site origin", "http://evil.example", "", "", 403},
		{"cross-site referer", "", "http://evil.example/page", "", 403},
		{"null origin", "null", "", "", 403},
		// What a browser states in Sec-Fetch-Site decides first: a link on
		// another page is a cross-site navigation even with no Origin and no Referer.
		{"cross-site navigation without a referer", "", "", "cross-site", 403},
		{"navigation from a sibling subdomain", "", "", "same-site", 403},
		{"cross-site against a same-site origin", "http://linx.example.org", "", "cross-site", 403},
		{"same-origin fetch", "", "", "same-origin", 303},
		{"address typed in the browser", "", "", "none", 303},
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
			w := doRemoteUploadRequest(mux, "/upload", headers)
			if w.Code != tc.want {
				t.Fatalf("status code = %d, want %d", w.Code, tc.want)
			}
		})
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
	json := map[string]string{"Accept": "application/json"}
	for _, path := range []string{"/missing", "/big"} {
		before := hits.Load()
		w := doRemoteUploadRequest(mux, "/upload?url="+url.QueryEscape(remote.URL+path), json)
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

	if w := doRemoteUploadRequest(mux, "/upload?url="+url.QueryEscape(remote.URL+"/file.txt"), nil); w.Code != http.StatusSeeOther {
		t.Fatalf("GET /upload?url=<a 200 answer> = %d, want 303", w.Code)
	}
}
