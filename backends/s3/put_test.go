package s3

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andreimarcu/linx-server/backends"
)

// spoolFiles counts the spool files Put creates in the system's temporary directory.
func spoolFiles(t *testing.T) int {
	t.Helper()

	entries, err := filepath.Glob(filepath.Join(os.TempDir(), "linx-server-upload*"))
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

// TestPutRemovesItsSpool: Put spools the upload to a temporary file and must take it away again on
// every way out. On Windows it did not: the removal ran before the close (two defers run in
// reverse), and an open file cannot be removed there, so every upload left a file behind.
func TestPutRemovesItsSpool(t *testing.T) {
	before := spoolFiles(t)
	b := S3Backend{}

	_, _ = b.Put("empty.txt", strings.NewReader(""), time.Time{}, "", "")
	_, _ = b.Put("file.txt", failingReader{err: errors.New("connection reset")}, time.Time{}, "", "")

	if after := spoolFiles(t); after != before {
		t.Fatalf("Put left %d spool file(s) behind in %s", after-before, os.TempDir())
	}
}

// TestPutRejectsEmptyBody: an empty upload is refused before anything is
// sent to the bucket, so the backend has no client at all here.
func TestPutRejectsEmptyBody(t *testing.T) {
	b := S3Backend{}

	_, err := b.Put("empty.txt", strings.NewReader(""), time.Time{}, "", "")
	if !errors.Is(err, backends.FileEmptyError) {
		t.Fatalf("Put of an empty body: got %v, want FileEmptyError", err)
	}
}

// failingReader fails on the first read.
type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

// TestPutReportsReaderError: a failure while the upload is being read is
// reported as itself, not as an empty file.
func TestPutReportsReaderError(t *testing.T) {
	readErr := errors.New("connection reset")
	b := S3Backend{}

	_, err := b.Put("file.txt", failingReader{err: readErr}, time.Time{}, "", "")
	if !errors.Is(err, readErr) {
		t.Fatalf("Put with a failing reader: got %v, want the reader's error", err)
	}
}
