package server

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/andreimarcu/linx-server/expiry"
)

// serveFileBackend scripts ServeFile: it may write part of a response and then
// fail, which is what an S3 GetObject failure used to be turned into.
type serveFileBackend struct {
	meta   backends.Metadata
	reader io.ReadCloser

	// partialBody is written before returning serveErr.
	partialBody string
	serveErr    error
}

func (b *serveFileBackend) Delete(key string) error { return nil }

func (b *serveFileBackend) Exists(key string) (bool, error) { return true, nil }

func (b *serveFileBackend) Head(key string) (backends.Metadata, error) {
	return b.meta, nil
}

func (b *serveFileBackend) Get(key string) (backends.Metadata, io.ReadCloser, error) {
	return b.meta, b.reader, nil
}

func (b *serveFileBackend) Put(key string, r io.Reader, expiry time.Time, deleteKey, accessKey string) (backends.Metadata, error) {
	return b.meta, nil
}

func (b *serveFileBackend) PutMetadata(key string, m backends.Metadata) error { return nil }

func (b *serveFileBackend) ServeFile(key string, w http.ResponseWriter, r *http.Request) error {
	if b.partialBody != "" {
		w.WriteHeader(http.StatusPartialContent)
		w.Write([]byte(b.partialBody))
	}
	return b.serveErr
}

func (b *serveFileBackend) Size(key string) (int64, error) { return b.meta.Size, nil }

func TestDirectRouteAttachesCharsetQualifiedHTML(t *testing.T) {
	serveTestConfig(t)
	mux := setup()
	const name = "document.html"
	serveUpload(t, name, "<!DOCTYPE html><html><p>Review fixture</p></html>", "")

	w := doServeRequest(mux, "/"+Config.SelifPath+name, nil)
	if w.Code != http.StatusOK || w.Header().Get("Content-Disposition") != "attachment" {
		t.Fatalf("HTML response = %d with disposition %q", w.Code, w.Header().Get("Content-Disposition"))
	}
	if contentType := w.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "text/html;") {
		t.Fatalf("Content-Type = %q, want HTML with parameters", contentType)
	}
}

func TestDirectRouteBackendErrorIsA500(t *testing.T) {
	serveTestConfig(t)
	mux := setup()

	name := generateBarename() + ".txt"
	serveInstallBackend(t, &serveFileBackend{
		meta: backends.Metadata{
			Size:      11,
			Mimetype:  "text/plain",
			Sha256sum: "abc",
			Expiry:    expiry.NeverExpire,
		},
		serveErr: errors.New("GetObject failed"),
	})

	w := doServeRequest(mux, "/"+Config.SelifPath+name, map[string]string{"Range": "bytes=0-4"})

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body: %q)", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "Could not read the file.") {
		t.Fatalf("body = %q, want the generic read error", w.Body.String())
	}
	if strings.Contains(w.Body.String(), "GetObject failed") {
		t.Fatalf("body leaked the backend error: %q", w.Body.String())
	}
	// The stale file headers must not survive into the error response.
	if got := w.Header().Get("Content-Length"); got == "11" {
		t.Fatal("the file Content-Length survived into the error response")
	}
	if got := w.Header().Get("Content-Range"); got != "" {
		t.Fatalf("Content-Range = %q, want it cleared", got)
	}
}

func TestDirectRouteCommittedResponseIsNotAppended(t *testing.T) {
	serveTestConfig(t)
	mux := setup()

	name := generateBarename() + ".txt"
	serveInstallBackend(t, &serveFileBackend{
		meta: backends.Metadata{
			Size:     5,
			Mimetype: "text/plain",
			Expiry:   expiry.NeverExpire,
		},
		partialBody: "parti",
		serveErr:    errors.New("copy failed"),
	})

	w := doServeRequest(mux, "/"+Config.SelifPath+name, nil)

	if w.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, want the committed 206", w.Code)
	}
	if w.Body.String() != "parti" {
		t.Fatalf("body = %q, want only the bytes written before the error", w.Body.String())
	}
}

func TestDirectRouteBackendNotFoundIs404(t *testing.T) {
	serveTestConfig(t)
	mux := setup()

	name := generateBarename() + ".txt"
	serveInstallBackend(t, &serveFileBackend{
		meta: backends.Metadata{
			Size:     5,
			Mimetype: "text/plain",
			Expiry:   expiry.NeverExpire,
		},
		serveErr: backends.NotFoundErr,
	})

	w := doServeRequest(mux, "/"+Config.SelifPath+name, nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
}

func TestDirectRouteServesContent(t *testing.T) {
	serveTestConfig(t)
	mux := setup()

	name := generateBarename() + ".txt"
	serveUpload(t, name, "hello world", "")

	w := doServeRequest(mux, "/"+Config.SelifPath+name, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET = %d, want 200 (body: %q)", w.Code, w.Body.String())
	}
	if w.Body.String() != "hello world" {
		t.Fatalf("body = %q, want the stored content", w.Body.String())
	}
	if got := w.Header().Get("Content-Length"); got != "11" {
		t.Fatalf("Content-Length = %q, want 11", got)
	}
	if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}
}
