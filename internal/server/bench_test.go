package server

// Benchmarks for the upload, direct-serve and display request paths. This is
// measurement code only: it does not change any production behaviour.
//
// Every benchmark installs its own Config, storage backend and temp
// directories, and restores the globals it replaced when the benchmark ends.
// Files written during the timed loop are deleted outside it, in batches.

import (
	"bytes"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/andreimarcu/linx-server/expiry"
)

const (
	// benchMaxSize is above the largest body any benchmark uploads, so the
	// MaxBytesReader wrappers in the upload handlers never trip.
	benchMaxSize int64 = 128 << 20

	// benchMaxPayload is the largest body any benchmark replays.
	benchMaxPayload = 64 << 20

	// benchCleanupBytes bounds how many uploaded bytes may pile up in the
	// temp storage directory before they are deleted (outside the timed
	// region).
	benchCleanupBytes int64 = 256 << 20
)

var (
	benchPayloadOnce sync.Once
	benchPayloadBuf  []byte
)

// benchPayloadBytes returns one deterministic, non-compressible body shared
// by every benchmark in the package. It is generated once per process, before
// any benchmark timer starts.
func benchPayloadBytes() []byte {
	benchPayloadOnce.Do(func() {
		benchPayloadBuf = make([]byte, benchMaxPayload)
		rnd := rand.New(rand.NewSource(20261205))
		if _, err := io.ReadFull(rnd, benchPayloadBuf); err != nil {
			panic("bench: could not generate payload: " + err.Error())
		}
	})
	return benchPayloadBuf
}

// benchName returns a fresh random lowercase name, so every upload writes a
// new file instead of overwriting a previous iteration's result.
func benchName(prefix string) string {
	return "bench-" + prefix + "-" + generateBarename()
}

// installBenchConfig installs the same known-good Config as setupTestConfig
// (remote_test.go), but for a *testing.B, which setupTestConfig's concrete
// *testing.T parameter does not accept. It also raises maxSize above the
// benchmarked upload sizes and restores the global Config, storageBackend and
// metaStorageBackend when the benchmark ends.
func installBenchConfig(b *testing.B) {
	b.Helper()

	oldConfig := Config
	oldStorage := storageBackend
	oldMeta := metaStorageBackend
	b.Cleanup(func() {
		Config = oldConfig
		storageBackend = oldStorage
		metaStorageBackend = oldMeta
	})

	Config.Bind = "127.0.0.1:0"
	Config.SiteURL = "http://linx.example.org/"
	Config.SitePath = "/"
	Config.SelifPath = "selif/"
	Config.FilesDir = b.TempDir()
	Config.MetaDir = b.TempDir()
	Config.SiteName = "linx"
	Config.MaxSize = benchMaxSize
	Config.MaxExpiry = 0
	Config.RealIP = false
	Config.NoLogs = true
	Config.AllowHotlink = false
	Config.FastCGI = false
	Config.RemoteUploads = false
	Config.RemoteUploadsAllowPrivate = false
	Config.RemoteUploadTimeout = 0
	Config.BasicAuth = false
	Config.AuthFile = ""
	Config.RemoteAuthFile = ""
	Config.AddHeaders = nil
	Config.NoDirectAgents = false
	Config.S3Endpoint = ""
	Config.S3Region = ""
	Config.S3Bucket = ""
	Config.S3ForcePathStyle = false
	Config.ForceRandomFilename = false
	Config.AccessKeyCookieExpiry = 0
	Config.CustomPagesDir = ""
	Config.CleanupEveryMinutes = 0
	Config.CertFile = ""
	Config.KeyFile = ""
	Config.ContentSecurityPolicy = "default-src 'self';"
	Config.FileContentSecurityPolicy = "default-src 'none';"
	Config.ReferrerPolicy = "same-origin"
	Config.FileReferrerPolicy = "same-origin"
	Config.XFrameOptions = "SAMEORIGIN"
}

// newBenchMux installs a benchmark Config and builds the mux exactly as the
// server does at start-up (which also installs the localfs backend).
func newBenchMux(b *testing.B) http.Handler {
	b.Helper()

	installBenchConfig(b)
	return setup()
}

// benchResponseWriter is a minimal http.ResponseWriter for benchmarks: it
// discards the response body but counts it. It implements io.ReaderFrom so the
// sendfile-style copy path used by http.ServeContent is exercised instead of
// falling back to a buffered copy.
type benchResponseWriter struct {
	header http.Header
	status int
	n      int64
}

func newBenchResponseWriter() *benchResponseWriter {
	return &benchResponseWriter{header: make(http.Header)}
}

func (w *benchResponseWriter) Header() http.Header { return w.header }

func (w *benchResponseWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
}

func (w *benchResponseWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	w.n += int64(len(p))
	return len(p), nil
}

func (w *benchResponseWriter) ReadFrom(r io.Reader) (int64, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := io.Copy(io.Discard, r)
	w.n += n
	return n, err
}

// reportThroughput reports the timed loop's throughput as MiB/s. Calling
// ReportMetric("MB/s", ...) also replaces the framework's own MB/s value from
// SetBytes, so the column is always bytes/elapsed across the timed region.
func reportThroughput(b *testing.B, n int64) {
	secs := b.Elapsed().Seconds()
	if secs <= 0 {
		return
	}
	b.ReportMetric(float64(n)/secs/(1<<20), "MB/s")
}

// benchUploadTracker records the names written by an upload benchmark and
// deletes them in batches while the timer is stopped. Deletion is not part of
// an upload's production cost, so it must not be timed; batching also keeps
// the temp directory from growing without bound.
type benchUploadTracker struct {
	b       *testing.B
	backend backends.StorageBackend
	pending []string
	bytes   int64
}

func newBenchUploadTracker(b *testing.B) *benchUploadTracker {
	b.Helper()

	t := &benchUploadTracker{
		b:       b,
		backend: storageBackend,
		pending: make([]string, 0, 64),
	}
	b.Cleanup(func() {
		for _, name := range t.pending {
			_ = t.backend.Delete(name)
		}
		t.pending = nil
	})
	return t
}

// add records an uploaded name and flushes the batch when it gets large
// enough. The flush happens outside the timed region.
func (t *benchUploadTracker) add(name string, size int64) {
	t.pending = append(t.pending, name)
	t.bytes += size
	if t.bytes >= benchCleanupBytes || len(t.pending) >= 64 {
		t.b.StopTimer()
		t.flush()
		t.b.StartTimer()
	}
}

func (t *benchUploadTracker) flush() {
	for _, name := range t.pending {
		_ = t.backend.Delete(name)
	}
	t.pending = t.pending[:0]
	t.bytes = 0
}

// storeBenchFile stores data once, outside any timed region, and schedules its
// deletion.
func storeBenchFile(b *testing.B, name string, data []byte) {
	b.Helper()

	backend := storageBackend
	if _, err := backend.Put(name, bytes.NewReader(data), expiry.NeverExpire, "bench-delete-key", ""); err != nil {
		b.Fatalf("store %s: %v", name, err)
	}
	b.Cleanup(func() {
		if err := backend.Delete(name); err != nil {
			b.Logf("cleanup delete %s: %v", name, err)
		}
	})
}

// benchPasteBody builds a urlencoded POST /upload body whose "content" field
// is contentSize bytes of varied, compressible-but-not-degenerate text.
func benchPasteBody(contentSize int) []byte {
	const line = "linx-server benchmark paste content line\n"

	var sb strings.Builder
	sb.Grow(contentSize + contentSize/2)
	for sb.Len() < contentSize {
		sb.WriteString(line)
	}
	content := sb.String()[:contentSize]

	values := url.Values{}
	values.Set("content", content)
	values.Set("extension", "txt")
	return []byte(values.Encode())
}

// BenchmarkPutUpload measures a whole PUT /upload/<name> request through the
// mux, including the router, the handler, SHA-256 and metadata generation, and
// the localfs write. A fresh name is used per iteration, so every iteration
// stores a new file.
func BenchmarkPutUpload(b *testing.B) {
	payload := benchPayloadBytes()

	for _, tc := range []struct {
		name string
		size int64
	}{
		{"64KiB", 64 << 10},
		{"1MiB", 1 << 20},
		{"16MiB", 16 << 20},
		{"64MiB", 64 << 20},
	} {
		b.Run(tc.name, func(b *testing.B) {
			mux := newBenchMux(b)
			tracker := newBenchUploadTracker(b)
			body := payload[:tc.size]

			b.SetBytes(tc.size)
			b.ReportAllocs()
			b.ResetTimer()

			for i := 0; i < b.N; i++ {
				name := benchName("put") + ".bin"
				req := httptest.NewRequest(http.MethodPut, "/upload/"+name, bytes.NewReader(body))
				w := newBenchResponseWriter()
				mux.ServeHTTP(w, req)
				if w.status != http.StatusOK {
					b.Fatalf("PUT /upload/%s: status %d", name, w.status)
				}
				tracker.add(name, tc.size)
			}

			b.StopTimer()
			tracker.flush()
			reportThroughput(b, tc.size)
		})
	}
}

// BenchmarkProcessUpload measures processUpload directly, without the router
// or the HTTP handler, so router and request-handling cost can be separated
// from metadata and storage cost.
func BenchmarkProcessUpload(b *testing.B) {
	payload := benchPayloadBytes()

	for _, tc := range []struct {
		name string
		size int64
	}{
		{"16MiB", 16 << 20},
		{"64MiB", 64 << 20},
	} {
		b.Run(tc.name, func(b *testing.B) {
			newBenchMux(b)
			tracker := newBenchUploadTracker(b)
			body := payload[:tc.size]

			b.SetBytes(tc.size)
			b.ReportAllocs()
			b.ResetTimer()

			for i := 0; i < b.N; i++ {
				upload, err := processUpload(UploadRequest{
					src:      bytes.NewReader(body),
					size:     tc.size,
					filename: benchName("process") + ".bin",
				})
				if err != nil {
					b.Fatalf("processUpload: %v", err)
				}
				tracker.add(upload.Filename, tc.size)
			}

			b.StopTimer()
			tracker.flush()
			reportThroughput(b, tc.size)
		})
	}
}

// BenchmarkPasteUpload measures POST /upload with a urlencoded text body, the
// paste path through uploadPostHandler.
func BenchmarkPasteUpload(b *testing.B) {
	for _, tc := range []struct {
		name string
		size int
	}{
		{"4KiB", 4 << 10},
		{"256KiB", 256 << 10},
	} {
		b.Run(tc.name, func(b *testing.B) {
			mux := newBenchMux(b)
			tracker := newBenchUploadTracker(b)
			body := benchPasteBody(tc.size)

			b.SetBytes(int64(tc.size))
			b.ReportAllocs()
			b.ResetTimer()

			for i := 0; i < b.N; i++ {
				req := httptest.NewRequest(http.MethodPost, "/upload", bytes.NewReader(body))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				req.Header.Set("Referer", Config.SiteURL)

				w := newBenchResponseWriter()
				mux.ServeHTTP(w, req)
				if w.status != http.StatusSeeOther {
					b.Fatalf("POST /upload: status %d", w.status)
				}

				name := strings.TrimPrefix(w.header.Get("Location"), Config.SitePath)
				if name == "" || strings.Contains(name, "/") {
					b.Fatalf("POST /upload: no usable filename in Location %q", w.header.Get("Location"))
				}
				tracker.add(name, int64(tc.size))
			}

			b.StopTimer()
			tracker.flush()
			reportThroughput(b, int64(tc.size))
		})
	}
}

// BenchmarkFileServe measures GET /selif/<name> through the mux, streaming a
// file that was stored once before the loop into a discarding writer.
func BenchmarkFileServe(b *testing.B) {
	payload := benchPayloadBytes()

	for _, tc := range []struct {
		name string
		size int64
	}{
		{"4KiB", 4 << 10},
		{"64KiB", 64 << 10},
		{"1MiB", 1 << 20},
		{"16MiB", 16 << 20},
	} {
		b.Run(tc.name, func(b *testing.B) {
			mux := newBenchMux(b)
			name := benchName("serve") + ".bin"
			storeBenchFile(b, name, payload[:tc.size])
			path := "/" + Config.SelifPath + name

			b.SetBytes(tc.size)
			b.ReportAllocs()
			b.ResetTimer()

			for i := 0; i < b.N; i++ {
				req := httptest.NewRequest(http.MethodGet, path, nil)
				w := newBenchResponseWriter()
				mux.ServeHTTP(w, req)
				if w.status != http.StatusOK || w.n != tc.size {
					b.Fatalf("GET %s: status %d, body %d bytes", path, w.status, w.n)
				}
			}

			b.StopTimer()
			reportThroughput(b, tc.size)
		})
	}
}

// BenchmarkFileServeRange measures the same direct route with a Range request
// over a 16 MiB file: bytes=1000-99999.
func BenchmarkFileServeRange(b *testing.B) {
	const (
		size       = 16 << 20
		rangeStart = 1000
		rangeEnd   = 99999
		wantBytes  = rangeEnd - rangeStart + 1
	)

	mux := newBenchMux(b)
	name := benchName("range") + ".bin"
	storeBenchFile(b, name, benchPayloadBytes()[:size])
	path := "/" + Config.SelifPath + name

	b.SetBytes(wantBytes)
	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", rangeStart, rangeEnd))
		w := newBenchResponseWriter()
		mux.ServeHTTP(w, req)
		if w.status != http.StatusPartialContent || w.n != wantBytes {
			b.Fatalf("GET %s (range): status %d, body %d bytes", path, w.status, w.n)
		}
	}

	b.StopTimer()
	reportThroughput(b, wantBytes)
}

// BenchmarkFileHead measures storageBackend.Head: opening the metadata file
// and decoding its JSON.
func BenchmarkFileHead(b *testing.B) {
	newBenchMux(b)
	name := benchName("head") + ".bin"
	storeBenchFile(b, name, benchPayloadBytes()[:16<<20])

	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		if _, err := storageBackend.Head(name); err != nil {
			b.Fatalf("Head(%s): %v", name, err)
		}
	}
}

// BenchmarkFileDisplay measures GET /<name> for a small text file through the
// mux: metadata read, readDisplayContents and the html/template shell.
// newBenchMux runs setup(), which loads the embedded interface the same way
// server.go does at start-up.
func BenchmarkFileDisplay(b *testing.B) {
	mux := newBenchMux(b)
	name := benchName("display") + ".txt"
	storeBenchFile(b, name, []byte("linx-server display benchmark content\n"))
	path := "/" + name

	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		w := newBenchResponseWriter()
		mux.ServeHTTP(w, req)
		if w.status != http.StatusOK || w.n == 0 {
			b.Fatalf("GET %s: status %d, body %d bytes", path, w.status, w.n)
		}
	}
}
