package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/andreimarcu/linx-server/expiry"
)

// serve2HeaderCountingWriter counts WriteHeader calls so a response written a
// second time into the same recorder can be detected.
type serve2HeaderCountingWriter struct {
	*httptest.ResponseRecorder
	headerWrites int
}

func (w *serve2HeaderCountingWriter) WriteHeader(code int) {
	w.headerWrites++
	w.ResponseRecorder.WriteHeader(code)
}

// TestDisplayMissingContentFileIs500 exercises the real localfs backend with a
// metadata entry whose content file is gone. Get fails before returning a
// reader; the handler must surface that error instead of reading the nil
// reader and writing a second response.
func TestDisplayMissingContentFileIs500(t *testing.T) {
	serveTestConfig(t)

	oldBackend := storageBackend
	t.Cleanup(func() {
		storageBackend = oldBackend
	})
	setup()

	name := generateBarename() + ".txt"
	if err := storageBackend.PutMetadata(name, backends.Metadata{
		Mimetype:  "text/plain",
		Sha256sum: "abc",
		Size:      5,
		Expiry:    expiry.NeverExpire,
	}); err != nil {
		t.Fatalf("could not write metadata for %q: %v", name, err)
	}

	metadata, err := storageBackend.Head(name)
	if err != nil {
		t.Fatalf("Head(%q) = %v", name, err)
	}

	w := &serve2HeaderCountingWriter{ResponseRecorder: httptest.NewRecorder()}
	req := httptest.NewRequest("GET", "/"+name, nil)
	fileDisplayHandler(w, req, name, metadata)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body: %q)", w.Code, w.Body.String())
	}
	if w.headerWrites != 1 {
		t.Fatalf("WriteHeader called %d times, want exactly 1", w.headerWrites)
	}
	_, page, _ := shellTestParse(t, w.Body.String())
	if page["kind"] != "error" || page["status"].(float64) != 500 {
		t.Fatalf("body = %q, want the 500 error page", w.Body.String())
	}
}
