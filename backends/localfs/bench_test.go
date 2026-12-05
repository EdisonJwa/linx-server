package localfs

// Benchmarks for the localfs backend and the helpers it calls on every write.
// They are measurement code only: no production behaviour is changed here.

import (
	"archive/tar"
	"bytes"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andreimarcu/linx-server/expiry"
	"github.com/andreimarcu/linx-server/helpers"
)

const (
	// benchMaxPayload is the largest body any benchmark here replays.
	benchMaxPayload = 64 << 20

	// benchCleanupBytes bounds how many written bytes may pile up in the temp
	// storage directories before they are deleted (outside the timed region).
	benchCleanupBytes int64 = 256 << 20
)

var (
	benchPayloadOnce sync.Once
	benchPayloadBuf  []byte
	benchFileSeq     atomic.Uint64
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

// benchName returns a filename unique within the process.
func benchName(prefix string) string {
	return fmt.Sprintf("bench-%s-%d", prefix, benchFileSeq.Add(1))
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

// benchPendingFiles deletes the files a write benchmark created in batches
// while the timer is stopped. Production never deletes after an upload, so
// deletion must not be part of the measurement; batching also keeps the temp
// directories from growing without bound.
type benchPendingFiles struct {
	b       *testing.B
	backend LocalfsBackend
	pending []string
	bytes   int64
}

func newBenchPendingFiles(b *testing.B, backend LocalfsBackend) *benchPendingFiles {
	b.Helper()

	p := &benchPendingFiles{
		b:       b,
		backend: backend,
		pending: make([]string, 0, 32),
	}
	b.Cleanup(func() {
		for _, name := range p.pending {
			_ = p.backend.Delete(name)
		}
		p.pending = nil
	})
	return p
}

// add records a written name and flushes the batch when it gets large enough.
// The flush happens outside the timed region.
func (p *benchPendingFiles) add(name string, size int64) {
	p.pending = append(p.pending, name)
	p.bytes += size
	if p.bytes >= benchCleanupBytes || len(p.pending) >= 32 {
		p.b.StopTimer()
		p.flush()
		p.b.StartTimer()
	}
}

func (p *benchPendingFiles) flush() {
	for _, name := range p.pending {
		_ = p.backend.Delete(name)
	}
	p.pending = p.pending[:0]
	p.bytes = 0
}

// BenchmarkLocalfsPut measures LocalfsBackend.Put directly. The reader has the
// same shape processUpload passes: the first 512 bytes (already consumed for
// MIME detection) followed by the rest of the body.
func BenchmarkLocalfsPut(b *testing.B) {
	payload := benchPayloadBytes()

	for _, tc := range []struct {
		name string
		size int64
	}{
		{"16MiB", 16 << 20},
		{"64MiB", 64 << 20},
	} {
		b.Run(tc.name, func(b *testing.B) {
			backend := NewLocalfsBackend(b.TempDir(), b.TempDir())
			pending := newBenchPendingFiles(b, backend)
			body := payload[:tc.size]
			header, rest := body[:512], body[512:]

			b.SetBytes(tc.size)
			b.ReportAllocs()
			b.ResetTimer()

			for i := 0; i < b.N; i++ {
				name := benchName("put") + ".bin"
				src := io.MultiReader(bytes.NewReader(header), bytes.NewReader(rest))
				if _, err := backend.Put(name, src, expiry.NeverExpire, "bench-delete-key", ""); err != nil {
					b.Fatalf("Put(%s): %v", name, err)
				}
				pending.add(name, tc.size)
			}

			b.StopTimer()
			pending.flush()
			reportThroughput(b, tc.size)
		})
	}
}

// BenchmarkLocalfsGet measures Get (metadata read plus open) followed by a
// full read of a 16 MiB file and closing the reader.
func BenchmarkLocalfsGet(b *testing.B) {
	const size = 16 << 20

	backend := NewLocalfsBackend(b.TempDir(), b.TempDir())
	name := benchName("get") + ".bin"
	if _, err := backend.Put(name, bytes.NewReader(benchPayloadBytes()[:size]), expiry.NeverExpire, "bench-delete-key", ""); err != nil {
		b.Fatalf("store %s: %v", name, err)
	}
	b.Cleanup(func() {
		if err := backend.Delete(name); err != nil {
			b.Logf("cleanup delete %s: %v", name, err)
		}
	})

	b.SetBytes(size)
	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		metadata, reader, err := backend.Get(name)
		if err != nil {
			b.Fatalf("Get(%s): %v", name, err)
		}
		n, readErr := io.Copy(io.Discard, reader)
		closeErr := reader.Close()
		if readErr != nil || closeErr != nil || n != metadata.Size {
			b.Fatalf("read %s: %d bytes (want %d), read err %v, close err %v", name, n, metadata.Size, readErr, closeErr)
		}
	}

	b.StopTimer()
	reportThroughput(b, size)
}

// BenchmarkLocalfsHead measures LocalfsBackend.Head on a stored file.
func BenchmarkLocalfsHead(b *testing.B) {
	const size = 16 << 20

	backend := NewLocalfsBackend(b.TempDir(), b.TempDir())
	name := benchName("head") + ".bin"
	if _, err := backend.Put(name, bytes.NewReader(benchPayloadBytes()[:size]), expiry.NeverExpire, "bench-delete-key", ""); err != nil {
		b.Fatalf("store %s: %v", name, err)
	}
	b.Cleanup(func() {
		if err := backend.Delete(name); err != nil {
			b.Logf("cleanup delete %s: %v", name, err)
		}
	})

	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		if _, err := backend.Head(name); err != nil {
			b.Fatalf("Head(%s): %v", name, err)
		}
	}
}

// BenchmarkGenerateMetadata measures helpers.GenerateMetadata on a 64 MiB
// file: the MIME sniff plus the full SHA-256 pass localfs.Put performs after
// writing the body.
func BenchmarkGenerateMetadata(b *testing.B) {
	const size = 64 << 20

	path := filepath.Join(b.TempDir(), "payload.bin")
	if err := os.WriteFile(path, benchPayloadBytes()[:size], 0o600); err != nil {
		b.Fatalf("write payload: %v", err)
	}

	f, err := os.Open(path)
	if err != nil {
		b.Fatalf("open payload: %v", err)
	}
	defer f.Close()

	b.SetBytes(size)
	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			b.Fatalf("seek payload: %v", err)
		}
		metadata, err := helpers.GenerateMetadata(f)
		if err != nil {
			b.Fatalf("GenerateMetadata: %v", err)
		}
		if metadata.Size != size || metadata.Sha256sum == "" {
			b.Fatalf("GenerateMetadata: size %d, sha256 %q", metadata.Size, metadata.Sha256sum)
		}
	}

	b.StopTimer()
	reportThroughput(b, size)
}

// BenchmarkListArchiveFiles measures helpers.ListArchiveFiles on a tar built
// from about 200 small entries.
func BenchmarkListArchiveFiles(b *testing.B) {
	const entries = 200

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for i := 0; i < entries; i++ {
		data := []byte(fmt.Sprintf("linx archive benchmark entry %03d\n", i))
		hdr := &tar.Header{
			Name:    fmt.Sprintf("dir%02d/file-%03d.txt", i%10, i),
			Mode:    0o644,
			Size:    int64(len(data)),
			ModTime: time.Unix(0, 0),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			b.Fatalf("tar header %d: %v", i, err)
		}
		if _, err := tw.Write(data); err != nil {
			b.Fatalf("tar body %d: %v", i, err)
		}
	}
	if err := tw.Close(); err != nil {
		b.Fatalf("close tar: %v", err)
	}
	tarBytes := buf.Bytes()

	r := bytes.NewReader(tarBytes)
	b.SetBytes(int64(len(tarBytes)))
	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		if _, err := r.Seek(0, io.SeekStart); err != nil {
			b.Fatalf("seek tar: %v", err)
		}
		files, err := helpers.ListArchiveFiles("application/x-tar", int64(len(tarBytes)), r)
		if err != nil {
			b.Fatalf("ListArchiveFiles: %v", err)
		}
		if len(files) != entries {
			b.Fatalf("ListArchiveFiles: %d entries, want %d", len(files), entries)
		}
	}

	b.StopTimer()
	reportThroughput(b, int64(len(tarBytes)))
}
