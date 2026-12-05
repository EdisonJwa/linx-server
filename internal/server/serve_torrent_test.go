package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/andreimarcu/linx-server/expiry"
)

func doServeRequest(mux http.Handler, target string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

func TestTorrentRequiresAccessKey(t *testing.T) {
	serveTestConfig(t)
	mux := setup()

	name := generateBarename() + ".txt"
	serveUpload(t, name, "protected torrent content", "k1")

	cases := []struct {
		name       string
		headers    map[string]string
		wantOK     bool
		wantStatus int
	}{
		{"no key", nil, false, http.StatusUnauthorized},
		{"wrong key header", map[string]string{accessKeyHeaderName: "nope"}, false, http.StatusUnauthorized},
		{"wrong key query", nil, false, http.StatusUnauthorized},
		{"correct key header", map[string]string{accessKeyHeaderName: "k1"}, true, http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target := "/" + name + "/torrent"
			headers := tc.headers
			if tc.name == "wrong key query" {
				target += "?access_key=nope"
			}

			w := doServeRequest(mux, target, headers)

			if w.Code != tc.wantStatus {
				t.Fatalf("GET %s = %d, want %d (body: %q)", target, w.Code, tc.wantStatus, w.Body.String())
			}

			body := w.Body.String()
			hasTorrentBytes := strings.Contains(body, "8:encoding") || strings.Contains(body, "4:info")
			if tc.wantOK && !hasTorrentBytes {
				t.Fatalf("GET %s did not return a torrent: %q", target, body)
			}
			if !tc.wantOK {
				if hasTorrentBytes {
					t.Fatalf("GET %s leaked torrent bytes without the access key: %q", target, body)
				}
				if w.Code == http.StatusUnauthorized && !strings.Contains(body, "401 Unauthorized") {
					t.Fatalf("GET %s did not return the 401 page: %q", target, body)
				}
			}
		})
	}
}

func TestTorrentWithoutAccessKeyUnchanged(t *testing.T) {
	serveTestConfig(t)
	mux := setup()

	name := generateBarename() + ".txt"
	serveUpload(t, name, "open torrent content", "")

	w := doServeRequest(mux, "/"+name+"/torrent", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /%s/torrent = %d, want 200 (body: %q)", name, w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "4:info") {
		t.Fatalf("GET /%s/torrent did not return a torrent: %q", name, w.Body.String())
	}
	if disposition := w.Header().Get("Content-Disposition"); !strings.Contains(disposition, name+".torrent") {
		t.Fatalf("Content-Disposition = %q, want the fixture name", disposition)
	}
}

func TestTorrentAccessKeyJSONError(t *testing.T) {
	serveTestConfig(t)
	mux := setup()

	name := generateBarename() + ".txt"
	serveUpload(t, name, "protected torrent content", "k1")

	w := doServeRequest(mux, "/"+name+"/torrent", map[string]string{"Accept": "application/json"})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("GET /%s/torrent = %d, want 401", name, w.Code)
	}
	if !strings.Contains(w.Body.String(), errInvalidAccessKey.Error()) {
		t.Fatalf("body = %q, want the invalid access key error", w.Body.String())
	}
	if strings.Contains(w.Body.String(), "4:info") {
		t.Fatal("the JSON error response leaked torrent bytes")
	}
}

func TestTorrentAccessKeyCookieAccepted(t *testing.T) {
	serveTestConfig(t)
	mux := setup()

	name := generateBarename() + ".txt"
	serveUpload(t, name, "protected torrent content", "k1")

	req := httptest.NewRequest("GET", "/"+name+"/torrent", nil)
	req.AddCookie(&http.Cookie{Name: accessKeyHeaderName, Value: "k1"})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("GET /%s/torrent with the access cookie = %d, want 200", name, w.Code)
	}
}

func TestTorrentNotFoundUnchanged(t *testing.T) {
	serveTestConfig(t)
	mux := setup()

	w := doServeRequest(mux, "/"+generateBarename()+"/torrent", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("GET a missing torrent = %d, want 404", w.Code)
	}
}

// serveTorrentClosedBackend records whether the reader handed to the torrent
// handler gets closed.
type serveTorrentClosedBackend struct {
	serveFakeBackend
}

func TestTorrentClosesReader(t *testing.T) {
	serveTestConfig(t)
	mux := setup()

	reader := &serveTrackingReadCloser{Reader: strings.NewReader("content")}
	backend := &serveTorrentClosedBackend{serveFakeBackend{
		meta:   backends.Metadata{Size: 7, Mimetype: "text/plain", Expiry: expiry.NeverExpire},
		reader: reader,
	}}
	serveInstallBackend(t, backend)

	name := generateBarename() + ".txt"
	w := doServeRequest(mux, "/"+name+"/torrent", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /%s/torrent = %d, want 200", name, w.Code)
	}
	if !reader.wasClosed() {
		t.Fatal("the torrent handler did not close the storage reader")
	}
}

// serveTorrentFreshBackend hands out a fresh reader on every Get, so a test can
// count how often the torrent handler read the stored object.
type serveTorrentFreshBackend struct {
	serveFakeBackend
	newReader func() io.ReadCloser
}

func (b *serveTorrentFreshBackend) Get(key string) (backends.Metadata, io.ReadCloser, error) {
	atomic.AddInt32(&b.getHits, 1)
	return b.meta, b.newReader(), nil
}

func TestTorrentSkipsCacheWithoutContentHash(t *testing.T) {
	serveTestConfig(t)
	mux := setup()

	backend := &serveTorrentFreshBackend{
		serveFakeBackend{meta: backends.Metadata{Size: 7, Mimetype: "text/plain", Expiry: expiry.NeverExpire}},
		func() io.ReadCloser { return io.NopCloser(strings.NewReader("content")) },
	}
	serveInstallBackend(t, backend)

	name := generateBarename() + ".txt"
	for i := 0; i < 2; i++ {
		w := doServeRequest(mux, "/"+name+"/torrent", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %d /%s/torrent = %d, want 200", i+1, name, w.Code)
		}
		if !strings.Contains(w.Body.String(), "4:info") {
			t.Fatalf("GET %d /%s/torrent did not return a torrent", i+1, name)
		}
	}
	if got := atomic.LoadInt32(&backend.getHits); got != 2 {
		t.Fatalf("storage reads = %d, want 2: a record with no content hash must not be cached", got)
	}
}

func TestTorrentCacheUsedWithContentHash(t *testing.T) {
	serveTestConfig(t)
	mux := setup()

	backend := &serveTorrentFreshBackend{
		serveFakeBackend{meta: backends.Metadata{
			Size:      7,
			Mimetype:  "text/plain",
			Expiry:    expiry.NeverExpire,
			Sha256sum: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		}},
		func() io.ReadCloser { return io.NopCloser(strings.NewReader("content")) },
	}
	serveInstallBackend(t, backend)

	name := generateBarename() + ".txt"
	for i := 0; i < 2; i++ {
		w := doServeRequest(mux, "/"+name+"/torrent", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %d /%s/torrent = %d, want 200", i+1, name, w.Code)
		}
	}
	if got := atomic.LoadInt32(&backend.getHits); got != 1 {
		t.Fatalf("storage reads = %d, want 1: a hashed record must be served from the cache", got)
	}
}
