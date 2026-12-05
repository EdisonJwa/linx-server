package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/andreimarcu/linx-server/expiry"
)

// serveDisplayResponse runs the display handler directly with the given backend
// so the storage lifecycle can be inspected without an upload path in between.
func serveDisplayResponse(t *testing.T, backend backends.StorageBackend, fileName string, metadata backends.Metadata) *httptest.ResponseRecorder {
	t.Helper()

	// setup() loads the templates the handler renders through; its router is
	// not used here.
	setup()
	serveInstallBackend(t, backend)

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/"+fileName, nil)
	fileDisplayHandler(w, req, fileName, metadata)
	return w
}

func TestDisplayHandlerGetErrorDoesNotPanic(t *testing.T) {
	serveTestConfig(t)

	cases := []struct {
		name     string
		fileName string
		meta     backends.Metadata
		backend  *serveFakeBackend
	}{
		{
			name:     "text file with failing Get",
			fileName: "notes.txt",
			meta:     backends.Metadata{Size: 10, Mimetype: "text/plain", Expiry: expiry.NeverExpire},
			backend:  &serveFakeBackend{meta: backends.Metadata{Size: 10, Mimetype: "text/plain"}, getErr: errors.New("storage unavailable")},
		},
		{
			name:     "markdown file with failing Get",
			fileName: "readme.md",
			meta:     backends.Metadata{Size: 10, Mimetype: "text/plain", Expiry: expiry.NeverExpire},
			backend:  &serveFakeBackend{meta: backends.Metadata{Size: 10, Mimetype: "text/plain"}, getErr: errors.New("storage unavailable")},
		},
		{
			name:     "story file with failing Get",
			fileName: "story.story",
			meta:     backends.Metadata{Size: 10, Mimetype: "text/plain", Expiry: expiry.NeverExpire},
			backend:  &serveFakeBackend{meta: backends.Metadata{Size: 10, Mimetype: "text/plain"}, getErr: errors.New("storage unavailable")},
		},
		{
			name:     "text file with nil reader and no error",
			fileName: "nil.txt",
			meta:     backends.Metadata{Size: 10, Mimetype: "text/plain", Expiry: expiry.NeverExpire},
			backend:  &serveFakeBackend{meta: backends.Metadata{Size: 10, Mimetype: "text/plain"}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := serveDisplayResponse(t, tc.backend, tc.fileName, tc.meta)

			if w.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500 (body: %q)", w.Code, w.Body.String())
			}
			body := w.Body.String()
			_, page, _ := shellTestParse(t, body)
			if page["kind"] != "error" || page["status"].(float64) != 500 {
				t.Fatalf("body state = %v, want the 500 error page", page)
			}
			// The page names the failure without the storage's own words (they can
			// name a path or a provider); those go to the log.
			if !strings.Contains(body, "Could not read the file.") || strings.Contains(body, "storage unavailable") {
				t.Fatalf("body = %q, want the 500 page with its own message and not the storage error", body)
			}
		})
	}
}

func TestDisplayHandlerClosesReader(t *testing.T) {
	serveTestConfig(t)

	cases := []struct {
		name     string
		fileName string
	}{
		{"text", "notes.txt"},
		{"markdown", "readme.md"},
		{"story", "story.story"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reader := &serveTrackingReadCloser{Reader: strings.NewReader("# hello")}
			backend := &serveFakeBackend{
				meta:   backends.Metadata{Size: 7, Mimetype: "text/plain", Expiry: expiry.NeverExpire},
				reader: reader,
			}

			w := serveDisplayResponse(t, backend, tc.fileName, backend.meta)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body: %q)", w.Code, w.Body.String())
			}
			if !reader.wasClosed() {
				t.Fatal("the display handler did not close the storage reader")
			}
		})
	}
}

func TestDisplayHandlerSkipsOversizedPreview(t *testing.T) {
	serveTestConfig(t)

	// A reader that would fail the test if it were read at all.
	reader := &serveTrackingReadCloser{Reader: strings.NewReader("should not be read")}
	backend := &serveFakeBackend{
		meta:   backends.Metadata{Size: maxDisplayFileSizeBytes + 1, Mimetype: "text/plain", Expiry: expiry.NeverExpire},
		reader: reader,
	}

	w := serveDisplayResponse(t, backend, "big.txt", backend.meta)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %q)", w.Code, w.Body.String())
	}
	if !reader.wasClosed() {
		t.Fatal("the oversized preview left the storage reader open")
	}
	if strings.Contains(w.Body.String(), "should not be read") {
		t.Fatal("the oversized preview was inlined anyway")
	}
}

func TestDisplayHandlerJSONUnchanged(t *testing.T) {
	serveTestConfig(t)

	// The JSON branch must not touch storage at all.
	backend := &serveFakeBackend{meta: backends.Metadata{Size: 3, Mimetype: "text/plain"}}
	serveInstallBackend(t, backend)

	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/notes.txt", nil)
	req.Header.Set("Accept", "application/json")
	fileDisplayHandler(w, req, "notes.txt", backends.Metadata{
		Size: 3, Mimetype: "text/plain", Sha256sum: "abc", Expiry: expiry.NeverExpire,
	})

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{`"filename":"notes.txt"`, `"sha256sum":"abc"`, `"size":"3"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("body = %q, want it to contain %q", body, want)
		}
	}
}
