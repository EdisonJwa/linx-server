package server

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/andreimarcu/linx-server/expiry"
)

// serveTestConfig installs a deterministic Config for a test and restores the
// previous one when the test ends.
func serveTestConfig(t *testing.T) {
	t.Helper()

	oldConfig := Config
	t.Cleanup(func() {
		Config = oldConfig
	})

	Config.SiteURL = "http://linx.example.org/"
	Config.SitePath = "/"
	Config.SelifPath = "selif"
	Config.FilesDir = t.TempDir()
	Config.MetaDir = t.TempDir()
	Config.SiteName = "linx"
	Config.MaxSize = 1 << 20
	Config.NoLogs = true
	Config.AllowHotlink = false
	Config.ContentSecurityPolicy = "default-src 'none';"
	Config.ReferrerPolicy = "strict-origin-when-cross-origin"
	Config.XFrameOptions = "SAMEORIGIN"
	Config.FileContentSecurityPolicy = "default-src 'none';"
	Config.FileReferrerPolicy = "strict-origin-when-cross-origin"
	Config.AccessKeyCookieExpiry = 0
}

// serveTrackingReadCloser records whether it was closed.
type serveTrackingReadCloser struct {
	io.Reader
	closed int32
}

func (r *serveTrackingReadCloser) Close() error {
	atomic.StoreInt32(&r.closed, 1)
	return nil
}

func (r *serveTrackingReadCloser) wasClosed() bool {
	return atomic.LoadInt32(&r.closed) == 1
}

// serveFakeBackend is a minimal StorageBackend whose Get result is scripted, so
// the display handler can be tested against failing and nil readers.
type serveFakeBackend struct {
	meta    backends.Metadata
	getErr  error
	reader  io.ReadCloser
	getHits int32
}

func (b *serveFakeBackend) Delete(key string) error { return nil }

func (b *serveFakeBackend) Exists(key string) (bool, error) { return true, nil }

func (b *serveFakeBackend) Head(key string) (backends.Metadata, error) {
	return b.meta, nil
}

func (b *serveFakeBackend) Get(key string) (backends.Metadata, io.ReadCloser, error) {
	atomic.AddInt32(&b.getHits, 1)
	return b.meta, b.reader, b.getErr
}

func (b *serveFakeBackend) Put(key string, r io.Reader, expiry time.Time, deleteKey, accessKey string) (backends.Metadata, error) {
	return backends.Metadata{}, nil
}

func (b *serveFakeBackend) PutMetadata(key string, m backends.Metadata) error { return nil }

func (b *serveFakeBackend) ServeFile(key string, w http.ResponseWriter, r *http.Request) error {
	return nil
}

func (b *serveFakeBackend) Size(key string) (int64, error) { return b.meta.Size, nil }

func serveInstallBackend(t *testing.T, backend backends.StorageBackend) {
	t.Helper()

	oldBackend := storageBackend
	storageBackend = backend
	t.Cleanup(func() {
		storageBackend = oldBackend
	})
}

// serveUpload stores a file through the active backend.
func serveUpload(t *testing.T, name, content, accessKey string) {
	t.Helper()

	if _, err := storageBackend.Put(name, strings.NewReader(content), expiry.NeverExpire, "delete-key", accessKey); err != nil {
		t.Fatalf("could not store %q: %v", name, err)
	}
}
