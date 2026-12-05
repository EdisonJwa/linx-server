package server

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

const serve2DirectContent = "hello world"

// serve2DirectFixture stores one file through the localfs backend that setup()
// wires from t.TempDir paths and returns the router, the file name and the
// quoted ETag the direct route advertises for it.
func serve2DirectFixture(t *testing.T) (http.Handler, string, string) {
	t.Helper()

	serveTestConfig(t)
	mux := setup()

	name := generateBarename() + ".txt"
	serveUpload(t, name, serve2DirectContent, "")

	sum := sha256.Sum256([]byte(serve2DirectContent))
	return mux, name, `"` + hex.EncodeToString(sum[:]) + `"`
}

func TestDirectRoutePlainGET(t *testing.T) {
	mux, name, etag := serve2DirectFixture(t)

	w := doServeRequest(mux, "/"+Config.SelifPath+name, nil)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %q)", w.Code, w.Body.String())
	}
	if w.Body.String() != serve2DirectContent {
		t.Fatalf("body = %q, want the stored content", w.Body.String())
	}
	if got := w.Header().Get("Etag"); got != etag {
		t.Fatalf("Etag = %q, want %q", got, etag)
	}
	if got := w.Header().Get("Content-Length"); got != "11" {
		t.Fatalf("Content-Length = %q, want 11", got)
	}
	if got := w.Header().Get("Cache-Control"); got != "public, no-cache" {
		t.Fatalf("Cache-Control = %q, want the unchanged caching policy", got)
	}
	if got := w.Header().Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want the stored mimetype", got)
	}
}

func TestDirectRouteIfNoneMatch(t *testing.T) {
	mux, name, etag := serve2DirectFixture(t)
	target := "/" + Config.SelifPath + name

	cases := []struct {
		name   string
		header string
		want   int
	}{
		{"strong match", etag, http.StatusNotModified},
		{"weak match", "W/" + etag, http.StatusNotModified},
		{"list containing match", `"deadbeef", ` + etag, http.StatusNotModified},
		{"star", "*", http.StatusNotModified},
		{"no match", `"deadbeef"`, http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := doServeRequest(mux, target, map[string]string{"If-None-Match": tc.header})

			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d (body: %q)", w.Code, tc.want, w.Body.String())
			}
			if tc.want != http.StatusNotModified {
				if w.Body.String() != serve2DirectContent {
					t.Fatalf("body = %q, want the stored content", w.Body.String())
				}
				return
			}
			if w.Body.Len() != 0 {
				t.Fatalf("304 body = %q, want it empty", w.Body.String())
			}
			if got := w.Header().Get("Content-Length"); got != "" {
				t.Fatalf("304 Content-Length = %q, want it dropped", got)
			}
			if got := w.Header().Get("Content-Type"); got != "" {
				t.Fatalf("304 Content-Type = %q, want it dropped", got)
			}
			if got := w.Header().Get("Etag"); got != etag {
				t.Fatalf("304 Etag = %q, want %q", got, etag)
			}
		})
	}
}

func TestDirectRouteIfMatch(t *testing.T) {
	mux, name, etag := serve2DirectFixture(t)
	target := "/" + Config.SelifPath + name

	cases := []struct {
		name   string
		header string
		want   int
	}{
		{"strong match", etag, http.StatusOK},
		{"star", "*", http.StatusOK},
		{"list containing match", `"deadbeef", ` + etag, http.StatusOK},
		{"mismatch", `"deadbeef"`, http.StatusPreconditionFailed},
		{"weak tag is not a strong match", "W/" + etag, http.StatusPreconditionFailed},
		{"unparseable item", "not-an-etag", http.StatusPreconditionFailed},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := doServeRequest(mux, target, map[string]string{"If-Match": tc.header})

			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d (body: %q)", w.Code, tc.want, w.Body.String())
			}
			if tc.want == http.StatusOK {
				if w.Body.String() != serve2DirectContent {
					t.Fatalf("body = %q, want the stored content", w.Body.String())
				}
				return
			}
			if w.Body.Len() != 0 {
				t.Fatalf("412 body = %q, want it empty", w.Body.String())
			}
		})
	}
}

func TestDirectRouteDatePreconditions(t *testing.T) {
	mux, name, _ := serve2DirectFixture(t)
	target := "/" + Config.SelifPath + name

	future := time.Now().Add(time.Hour).UTC().Format(http.TimeFormat)
	past := time.Now().Add(-24 * time.Hour).UTC().Format(http.TimeFormat)

	t.Run("If-Modified-Since in the future is 304", func(t *testing.T) {
		w := doServeRequest(mux, target, map[string]string{"If-Modified-Since": future})
		if w.Code != http.StatusNotModified {
			t.Fatalf("status = %d, want 304 (body: %q)", w.Code, w.Body.String())
		}
		if w.Body.Len() != 0 {
			t.Fatalf("304 body = %q, want it empty", w.Body.String())
		}
	})

	t.Run("If-Modified-Since in the past serves the file", func(t *testing.T) {
		w := doServeRequest(mux, target, map[string]string{"If-Modified-Since": past})
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body: %q)", w.Code, w.Body.String())
		}
		if w.Body.String() != serve2DirectContent {
			t.Fatalf("body = %q, want the stored content", w.Body.String())
		}
	})

	t.Run("If-Unmodified-Since in the past is 412", func(t *testing.T) {
		w := doServeRequest(mux, target, map[string]string{"If-Unmodified-Since": past})
		if w.Code != http.StatusPreconditionFailed {
			t.Fatalf("status = %d, want 412 (body: %q)", w.Code, w.Body.String())
		}
		if w.Body.Len() != 0 {
			t.Fatalf("412 body = %q, want it empty", w.Body.String())
		}
	})
}

func TestDirectRouteRange(t *testing.T) {
	mux, name, etag := serve2DirectFixture(t)
	target := "/" + Config.SelifPath + name

	t.Run("satisfiable range is 206", func(t *testing.T) {
		w := doServeRequest(mux, target, map[string]string{"Range": "bytes=0-4"})

		if w.Code != http.StatusPartialContent {
			t.Fatalf("status = %d, want 206 (body: %q)", w.Code, w.Body.String())
		}
		if w.Body.String() != "hello" {
			t.Fatalf("body = %q, want the requested range", w.Body.String())
		}
		if got := w.Header().Get("Content-Range"); got != "bytes 0-4/11" {
			t.Fatalf("Content-Range = %q, want bytes 0-4/11", got)
		}
		if got := w.Header().Get("Content-Length"); got != "5" {
			t.Fatalf("Content-Length = %q, want 5", got)
		}
		if got := w.Header().Get("Accept-Ranges"); got != "bytes" {
			t.Fatalf("Accept-Ranges = %q, want bytes", got)
		}
		if got := w.Header().Get("Etag"); got != etag {
			t.Fatalf("Etag = %q, want %q", got, etag)
		}
	})

	t.Run("unsatisfiable range is 416", func(t *testing.T) {
		w := doServeRequest(mux, target, map[string]string{"Range": "bytes=100-200"})

		if w.Code != http.StatusRequestedRangeNotSatisfiable {
			t.Fatalf("status = %d, want 416 (body: %q)", w.Code, w.Body.String())
		}
		if got := w.Header().Get("Content-Range"); got != "bytes */11" {
			t.Fatalf("Content-Range = %q, want bytes */11", got)
		}
	})
}

func TestDirectRouteMissingFileIs404(t *testing.T) {
	serveTestConfig(t)
	mux := setup()

	w := doServeRequest(mux, "/"+Config.SelifPath+"missing-file.txt", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body: %q)", w.Code, w.Body.String())
	}
}

// TestCheckETagPreconditionsNonGet covers the branch the GET-only route cannot
// reach: If-None-Match on a method other than GET/HEAD is a failed precondition
// rather than a 304.
func TestCheckETagPreconditionsNonGet(t *testing.T) {
	const etag = `"abc"`

	w := httptest.NewRecorder()
	w.Header().Set("Etag", etag)

	req := httptest.NewRequest("POST", "/selif/file.txt", nil)
	req.Header.Set("If-None-Match", etag)

	if done := checkETagPreconditions(w, req); !done {
		t.Fatal("checkETagPreconditions did not handle a matching If-None-Match")
	}
	if w.Code != http.StatusPreconditionFailed {
		t.Fatalf("status = %d, want 412", w.Code)
	}
}
