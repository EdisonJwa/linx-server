package s3

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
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

// TestStageRemovesItsSpool covers the staging path directly: Close must take
// the spool away after a commit, after a failed upload and without a commit at
// all. On Windows the removal only works once the handle is closed, so every
// way out has to close first.
func TestStageRemovesItsSpool(t *testing.T) {
	before := spoolFiles(t)

	// A failed upload: the spool is closed by the caller, after Commit failed.
	failing := S3Backend{
		bucket: "test-bucket",
		upload: func(context.Context, *s3.PutObjectInput) (*manager.UploadOutput, error) {
			return nil, errors.New("connection reset")
		},
	}
	staged, err := failing.Stage(context.Background(), strings.NewReader("abc12"), false)
	if err != nil {
		t.Fatalf("Stage returned an error: %v", err)
	}
	if _, err := staged.Commit(context.Background(), "file.txt", time.Time{}, "delete", ""); err == nil {
		t.Fatal("Commit reported success for a failed upload")
	}
	if err := staged.Close(); err != nil {
		t.Fatalf("Close after a failed Commit: %v", err)
	}

	// A successful upload: Commit has consumed the spool, Close removes it.
	succeeding := S3Backend{
		bucket: "test-bucket",
		upload: func(context.Context, *s3.PutObjectInput) (*manager.UploadOutput, error) {
			return &manager.UploadOutput{}, nil
		},
	}
	staged, err = succeeding.Stage(context.Background(), strings.NewReader("abc12"), true)
	if err != nil {
		t.Fatalf("Stage returned an error: %v", err)
	}
	if _, err := staged.Commit(context.Background(), "file.txt", time.Time{}, "delete", ""); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if err := staged.Close(); err != nil {
		t.Fatalf("Close after Commit: %v", err)
	}

	// An abandoned stage: nothing was committed, and Close still cleans up.
	staged, err = succeeding.Stage(context.Background(), strings.NewReader("abc12"), false)
	if err != nil {
		t.Fatalf("Stage returned an error: %v", err)
	}
	if err := staged.Close(); err != nil {
		t.Fatalf("Close without Commit: %v", err)
	}
	if err := staged.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}

	if after := spoolFiles(t); after != before {
		t.Fatalf("staging left %d spool file(s) behind in %s", after-before, os.TempDir())
	}
}

// TestStageRejectsEmptyBody: an empty upload is refused before anything is sent
// to the bucket, and leaves no spool file behind.
func TestStageRejectsEmptyBody(t *testing.T) {
	before := spoolFiles(t)

	staged, err := S3Backend{}.Stage(context.Background(), strings.NewReader(""), false)
	if !errors.Is(err, backends.FileEmptyError) {
		t.Fatalf("Stage of an empty body: got %v, want FileEmptyError", err)
	}
	if staged != nil {
		staged.Close()
		t.Fatal("Stage returned an upload for an empty body")
	}

	if after := spoolFiles(t); after != before {
		t.Fatalf("a rejected stage left %d spool file(s) behind", after-before)
	}
}

// TestStageReportsReaderError: a failure while the body is read is reported as
// itself, not as an empty file.
func TestStageReportsReaderError(t *testing.T) {
	readErr := errors.New("connection reset")

	staged, err := S3Backend{}.Stage(context.Background(), failingReader{err: readErr}, false)
	if !errors.Is(err, readErr) {
		t.Fatalf("Stage with a failing reader: got %v, want the reader's error", err)
	}
	if staged != nil {
		staged.Close()
		t.Fatal("Stage returned an upload for a failing reader")
	}
}

// TestStageStopsOnCancelledRead: a client that went away while its body was
// spooled must stop the copy instead of finishing it for nobody.
func TestStageStopsOnCancelledRead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	reader := &cancellingReader{cancel: cancel}

	staged, err := S3Backend{}.Stage(ctx, reader, false)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Stage error = %v, want context.Canceled", err)
	}
	if staged != nil {
		staged.Close()
		t.Fatal("Stage returned an upload for a cancelled request")
	}
}

// cancellingReader cancels the request after the first read, like a body whose
// client disconnected mid-upload.
type cancellingReader struct {
	cancel func()
	read   bool
}

func (r *cancellingReader) Read(p []byte) (int, error) {
	if r.read {
		return 0, io.EOF
	}
	r.read = true
	copy(p, "first chunk")
	r.cancel()
	return len("first chunk"), nil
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
