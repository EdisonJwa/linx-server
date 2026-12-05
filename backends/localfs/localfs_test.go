package localfs

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/andreimarcu/linx-server/backends"
)

// newTestBackend returns a backend whose files and metadata live in fresh
// temporary directories.
func newTestBackend(t *testing.T) LocalfsBackend {
	t.Helper()

	return NewLocalfsBackend(t.TempDir(), t.TempDir())
}

// assertMetadataEqual compares every field the metadata contract promises to
// keep. Expiry is stored as whole seconds and read back that way, so it is
// compared as an instant instead of by struct equality.
func assertMetadataEqual(t *testing.T, got, want backends.Metadata, context string) {
	t.Helper()

	if got.DeleteKey != want.DeleteKey {
		t.Errorf("%s: DeleteKey = %q, want %q", context, got.DeleteKey, want.DeleteKey)
	}
	if got.AccessKey != want.AccessKey {
		t.Errorf("%s: AccessKey = %q, want %q", context, got.AccessKey, want.AccessKey)
	}
	if got.Sha256sum != want.Sha256sum {
		t.Errorf("%s: Sha256sum = %q, want %q", context, got.Sha256sum, want.Sha256sum)
	}
	if got.Mimetype != want.Mimetype {
		t.Errorf("%s: Mimetype = %q, want %q", context, got.Mimetype, want.Mimetype)
	}
	if got.Size != want.Size {
		t.Errorf("%s: Size = %d, want %d", context, got.Size, want.Size)
	}
	if !got.Expiry.Equal(want.Expiry) {
		t.Errorf("%s: Expiry = %v, want %v", context, got.Expiry, want.Expiry)
	}
	if !reflect.DeepEqual(got.ArchiveFiles, want.ArchiveFiles) {
		t.Errorf("%s: ArchiveFiles = %v, want %v", context, got.ArchiveFiles, want.ArchiveFiles)
	}
}

func TestPutHeadGetRoundtrip(t *testing.T) {
	b := newTestBackend(t)

	content := "hello from the localfs backend"
	expiry := time.Now().Add(time.Hour).Truncate(time.Second)

	put, err := b.Put("k.txt", strings.NewReader(content), expiry, "delete-k", "access-k")
	if err != nil {
		t.Fatalf("Put: %v", err)
	}

	wantSum := sha256.Sum256([]byte(content))
	if put.Sha256sum != hex.EncodeToString(wantSum[:]) {
		t.Errorf("Put Sha256sum = %q, want %q", put.Sha256sum, hex.EncodeToString(wantSum[:]))
	}
	if put.Mimetype == "" {
		t.Error("Put returned an empty Mimetype")
	}
	if put.Size != int64(len(content)) {
		t.Errorf("Put Size = %d, want %d", put.Size, len(content))
	}
	if put.DeleteKey != "delete-k" {
		t.Errorf("Put DeleteKey = %q, want %q", put.DeleteKey, "delete-k")
	}
	if put.AccessKey != "access-k" {
		t.Errorf("Put AccessKey = %q, want %q", put.AccessKey, "access-k")
	}
	if !put.Expiry.Equal(expiry) {
		t.Errorf("Put Expiry = %v, want %v", put.Expiry, expiry)
	}

	head, err := b.Head("k.txt")
	if err != nil {
		t.Fatalf("Head: %v", err)
	}
	assertMetadataEqual(t, head, put, "Head after Put")

	got, f, err := b.Get("k.txt")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer f.Close()

	body, err := io.ReadAll(f)
	if err != nil {
		t.Fatalf("reading Get result: %v", err)
	}
	if string(body) != content {
		t.Errorf("Get body = %q, want %q", body, content)
	}
	assertMetadataEqual(t, got, put, "Get after Put")
}

func TestPutEmptyFile(t *testing.T) {
	b := newTestBackend(t)

	_, err := b.Put("empty.txt", strings.NewReader(""), time.Now().Add(time.Hour), "delete-k", "access-k")
	if !errors.Is(err, backends.FileEmptyError) {
		t.Fatalf("Put(empty) = %v, want %v", err, backends.FileEmptyError)
	}

	// The refused upload leaves nothing behind: neither the file nor the
	// temporary file it was written to.
	assertDirEmpty(t, b.filesPath, "after a refused empty upload")
	if _, headErr := b.Head("empty.txt"); !errors.Is(headErr, backends.NotFoundErr) {
		t.Fatalf("Head after a refused empty upload = %v, want %v", headErr, backends.NotFoundErr)
	}
}

// assertDirEmpty fails when dir holds any entry other than the backend's own
// lock and journal directories.
func assertDirEmpty(t *testing.T, dir string, when string) {
	t.Helper()

	names := visibleNames(t, dir, when)
	if len(names) != 0 {
		t.Fatalf("files left behind %s: %v", when, names)
	}
}

// visibleNames reports a directory's entries, hiding the coordination
// directories the backend keeps beside the metadata.
func visibleNames(t *testing.T, dir, when string) []string {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("reading %s %s: %v", dir, when, err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.Name() == lockDirName || entry.Name() == journalDirName {
			continue
		}
		names = append(names, entry.Name())
	}
	return names
}

// failingReader yields its data once and then fails, modelling a client that
// disconnects in the middle of an upload.
type failingReader struct {
	data []byte
	done bool
}

func (r *failingReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, errors.New("simulated read fault")
	}
	r.done = true
	return copy(p, r.data), nil
}

func TestPutReaderFault(t *testing.T) {
	b := newTestBackend(t)

	_, err := b.Put("partial.txt", &failingReader{data: []byte("partial bytes")}, time.Now().Add(time.Hour), "delete-k", "")
	if err == nil || !strings.Contains(err.Error(), "simulated read fault") {
		t.Fatalf("Put with a failing reader = %v, want the reader's error", err)
	}

	if exists, statErr := b.Exists("partial.txt"); statErr != nil || exists {
		t.Fatalf("a partial upload was left under its name: Exists = (%v, %v), want (false, nil)", exists, statErr)
	}
	assertDirEmpty(t, b.filesPath, "after a failed upload")
	if _, headErr := b.Head("partial.txt"); !errors.Is(headErr, backends.NotFoundErr) {
		t.Fatalf("a failed upload wrote metadata: Head = %v, want %v", headErr, backends.NotFoundErr)
	}
}

// A file must not be answerable under its name while it is still arriving.
// A new upload is made under its own name (a rename costs as much as writing
// a small file), so what keeps it unanswerable is that nothing is served
// before its metadata exists: the old backend's reader found a truncated file
// only because nothing stood between the name and the file.
func TestPutNewNameIsNotAnswerableUntilComplete(t *testing.T) {
	b := newTestBackend(t)

	// The reader delivers the first half, waits, then delivers the rest.
	release := make(chan struct{})
	r := io.MultiReader(strings.NewReader("first half "), &waitReader{wait: release}, strings.NewReader("second half"))

	done := make(chan error, 1)
	go func() {
		_, err := b.Put("arriving.txt", r, time.Now().Add(time.Hour), "delete-k", "")
		done <- err
	}()

	// Wait for the upload to have started: its file is on disk.
	var entries []os.DirEntry
	deadline := time.Now().Add(10 * time.Second)
	for {
		var err error
		entries, err = os.ReadDir(b.filesPath)
		if err == nil && len(entries) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the upload never started: the files directory has %d entries (%v)", len(entries), err)
		}
		time.Sleep(10 * time.Millisecond)
	}

	if _, err := b.Head("arriving.txt"); !errors.Is(err, backends.NotFoundErr) {
		t.Fatalf("Head during the upload = %v, want %v", err, backends.NotFoundErr)
	}
	if _, _, err := b.Get("arriving.txt"); !errors.Is(err, backends.NotFoundErr) {
		t.Fatalf("Get during the upload = %v, want %v", err, backends.NotFoundErr)
	}
	// The bytes are a temporary file until the upload finishes. The final name
	// is not created early: cleanup would otherwise unlink it as an orphan
	// while this write still had it open, and Put would then publish a
	// record for a file that is gone.
	if !strings.HasPrefix(entries[0].Name(), ".linx-upload-") {
		t.Fatalf("the files directory during the upload holds %q, want a temporary upload", entries[0].Name())
	}
	assertDirEmpty(t, b.metaPath, "during the upload")

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("Put: %v", err)
	}

	assertDirHolds(t, b.filesPath, "arriving.txt")
	_, f, err := b.Get("arriving.txt")
	if err != nil {
		t.Fatalf("Get after Put: %v", err)
	}
	defer f.Close()
	body, err := io.ReadAll(f)
	if err != nil {
		t.Fatalf("reading the stored file: %v", err)
	}
	if string(body) != "first half second half" {
		t.Fatalf("stored body = %q, want %q", body, "first half second half")
	}
}

// An upload that replaces a stored file writes beside it and renames over it
// once complete: until then the old file is served whole, never the new one
// half-written.
func TestPutOverwriteKeepsOldFileUntilComplete(t *testing.T) {
	b := newTestBackend(t)

	if _, err := b.Put("k.txt", strings.NewReader("old content"), time.Now().Add(time.Hour), "delete-1", ""); err != nil {
		t.Fatalf("first Put: %v", err)
	}

	release := make(chan struct{})
	r := io.MultiReader(strings.NewReader("new content "), &waitReader{wait: release}, strings.NewReader("whole"))
	done := make(chan error, 1)
	go func() {
		_, err := b.Put("k.txt", r, time.Now().Add(2*time.Hour), "delete-2", "")
		done <- err
	}()

	// The replacement is under way once its temporary file is on disk.
	deadline := time.Now().Add(10 * time.Second)
	for {
		entries, err := os.ReadDir(b.filesPath)
		if err == nil && len(entries) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the replacement never started: the files directory has %d entries (%v)", len(entries), err)
		}
		time.Sleep(10 * time.Millisecond)
	}

	metadata, f, err := b.Get("k.txt")
	if err != nil {
		t.Fatalf("Get during the replacement: %v", err)
	}
	body, err := io.ReadAll(f)
	f.Close()
	if err != nil {
		t.Fatalf("reading during the replacement: %v", err)
	}
	if string(body) != "old content" {
		t.Fatalf("body during the replacement = %q, want the old file whole", body)
	}
	if metadata.DeleteKey != "delete-1" {
		t.Fatalf("DeleteKey during the replacement = %q, want the old record's delete-1", metadata.DeleteKey)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("second Put: %v", err)
	}

	assertDirHolds(t, b.filesPath, "k.txt")
	_, f, err = b.Get("k.txt")
	if err != nil {
		t.Fatalf("Get after the replacement: %v", err)
	}
	defer f.Close()
	body, err = io.ReadAll(f)
	if err != nil {
		t.Fatalf("reading the replaced file: %v", err)
	}
	if string(body) != "new content whole" {
		t.Fatalf("body after the replacement = %q", body)
	}
}

// An upload that fails while it replaces a stored file leaves that file and
// its record exactly as they were.
func TestPutOverwriteFailureKeepsOldFile(t *testing.T) {
	b := newTestBackend(t)

	expiry := time.Now().Add(time.Hour).Truncate(time.Second)
	if _, err := b.Put("k.txt", strings.NewReader("old content"), expiry, "delete-1", "access-1"); err != nil {
		t.Fatalf("first Put: %v", err)
	}

	_, err := b.Put("k.txt", &failingReader{data: []byte("new content")}, expiry.Add(time.Hour), "delete-2", "")
	if err == nil || !strings.Contains(err.Error(), "simulated read fault") {
		t.Fatalf("Put with a failing reader = %v, want the reader's error", err)
	}

	metadata, f, err := b.Get("k.txt")
	if err != nil {
		t.Fatalf("Get after the failed replacement: %v", err)
	}
	defer f.Close()
	body, err := io.ReadAll(f)
	if err != nil {
		t.Fatalf("reading after the failed replacement: %v", err)
	}
	if string(body) != "old content" {
		t.Fatalf("body after the failed replacement = %q, want the old file", body)
	}
	if metadata.DeleteKey != "delete-1" || metadata.AccessKey != "access-1" || !metadata.Expiry.Equal(expiry) {
		t.Fatalf("record after the failed replacement = %+v, want the old one", metadata)
	}
	// Nothing of the attempt is left: no temporary file, no new record.
	assertDirHolds(t, b.filesPath, "k.txt")
	assertDirHolds(t, b.metaPath, "k.txt")
}

// waitReader blocks on wait when read, then ends without delivering anything.
type waitReader struct {
	wait chan struct{}
}

func (r *waitReader) Read([]byte) (int, error) {
	<-r.wait
	return 0, io.EOF
}

// assertDirHolds fails unless dir holds exactly the named entries, ignoring the
// backend's lock and journal directories.
func assertDirHolds(t *testing.T, dir string, want ...string) {
	t.Helper()

	got := visibleNames(t, dir, "")
	sort.Strings(got)
	sorted := append([]string(nil), want...)
	sort.Strings(sorted)
	if !reflect.DeepEqual(got, sorted) {
		t.Fatalf("%s holds %v, want exactly %v", dir, got, sorted)
	}
}

// Deleting a file whose data is already gone must still remove its metadata,
// or the record outlives the file for good.
func TestDeleteRemovesMetadataWithoutFile(t *testing.T) {
	b := newTestBackend(t)

	if _, err := b.Put("half-gone.txt", strings.NewReader("content"), time.Now().Add(time.Hour), "delete-k", ""); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := os.Remove(filepath.Join(b.filesPath, "half-gone.txt")); err != nil {
		t.Fatalf("removing the file behind the metadata: %v", err)
	}

	if err := b.Delete("half-gone.txt"); err != nil {
		t.Fatalf("Delete with the file already gone = %v, want nil", err)
	}
	assertDirEmpty(t, b.metaPath, "after Delete")

	// Neither part being there is not an error either.
	if err := b.Delete("half-gone.txt"); err != nil {
		t.Fatalf("Delete of a key with nothing left = %v, want nil", err)
	}
}

// A metadata record is replaced whole, so a reader never decodes a
// half-written one while another request rewrites it.
func TestPutMetadataReplacesWhole(t *testing.T) {
	b := newTestBackend(t)

	first := backends.Metadata{DeleteKey: "k1", Mimetype: "text/plain", Size: 1, Expiry: time.Unix(1700000000, 0), ArchiveFiles: []string(nil)}
	if err := b.PutMetadata("k.txt", first); err != nil {
		t.Fatalf("PutMetadata: %v", err)
	}

	second := first
	second.DeleteKey = "k2"
	second.Size = 2
	if err := b.PutMetadata("k.txt", second); err != nil {
		t.Fatalf("PutMetadata again: %v", err)
	}

	got, err := b.Head("k.txt")
	if err != nil {
		t.Fatalf("Head after the replacement: %v", err)
	}
	assertMetadataEqual(t, got, second, "Head after the replacement")
	assertDirHolds(t, b.metaPath, "k.txt")
}

func TestHeadNotFound(t *testing.T) {
	b := newTestBackend(t)

	if _, err := b.Head("missing.txt"); !errors.Is(err, backends.NotFoundErr) {
		t.Fatalf("Head of a missing key = %v, want %v", err, backends.NotFoundErr)
	}
}

// A new record is made under its own name, so for a moment it is on disk and
// empty. A reader arriving in that moment (or after a write that was cut off)
// must be answered "not there", not "corrupt".
func TestHeadEmptyMetadataIsNotFound(t *testing.T) {
	b := newTestBackend(t)

	if err := os.WriteFile(filepath.Join(b.metaPath, "empty"), nil, 0600); err != nil {
		t.Fatalf("writing an empty record: %v", err)
	}
	if _, err := b.Head("empty"); !errors.Is(err, backends.NotFoundErr) {
		t.Fatalf("Head of an empty record = %v, want %v", err, backends.NotFoundErr)
	}
}

func TestHeadBadMetadata(t *testing.T) {
	cases := []struct {
		name    string
		content string
	}{
		{"not json", "not json"},
		{"truncated object", `{"delete_key":`},
		{"wrong field type", `{"size":"big"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := newTestBackend(t)
			metaPath := filepath.Join(b.metaPath, "bad")
			if err := os.WriteFile(metaPath, []byte(tc.content), 0600); err != nil {
				t.Fatalf("writing corrupt metadata: %v", err)
			}

			if _, err := b.Head("bad"); !errors.Is(err, backends.BadMetadata) {
				t.Fatalf("Head with corrupt metadata = %v, want %v", err, backends.BadMetadata)
			}
		})
	}
}

func TestGetMissing(t *testing.T) {
	b := newTestBackend(t)

	_, f, err := b.Get("missing.txt")
	if !errors.Is(err, backends.NotFoundErr) {
		t.Fatalf("Get of a missing key = %v, want %v", err, backends.NotFoundErr)
	}
	if f != nil {
		t.Fatal("Get of a missing key returned a non-nil reader")
	}
}

func TestExists(t *testing.T) {
	b := newTestBackend(t)

	if _, err := b.Put("present.txt", strings.NewReader("here"), time.Now().Add(time.Hour), "delete-k", ""); err != nil {
		t.Fatalf("Put: %v", err)
	}

	exists, err := b.Exists("present.txt")
	if err != nil {
		t.Fatalf("Exists of a stored key: %v", err)
	}
	if !exists {
		t.Fatal("Exists of a stored key = false, want true")
	}

	exists, err = b.Exists("absent.txt")
	if err != nil {
		t.Fatalf("Exists of a missing key returned an error: %v", err)
	}
	if exists {
		t.Fatal("Exists of a missing key = true, want false")
	}
}

// A missing file is not a storage fault: only a stat call that fails for
// another reason may return an error.
func TestExistsStorageFault(t *testing.T) {
	b := newTestBackend(t)

	// A NUL byte cannot appear in a path on any supported platform, so stat
	// fails with something other than "does not exist".
	badKey := "bad" + string(rune(0)) + "key"
	exists, err := b.Exists(badKey)
	if err == nil {
		t.Fatal("Exists with an unusable path returned no error")
	}
	if exists {
		t.Fatal("Exists with an unusable path = true, want false")
	}
	if os.IsNotExist(err) {
		t.Fatalf("Exists reported an unusable path as a missing file: %v", err)
	}
}

func TestDelete(t *testing.T) {
	b := newTestBackend(t)

	if _, err := b.Put("gone.txt", strings.NewReader("to be deleted"), time.Now().Add(time.Hour), "delete-k", ""); err != nil {
		t.Fatalf("Put: %v", err)
	}

	if err := b.Delete("gone.txt"); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	exists, err := b.Exists("gone.txt")
	if err != nil {
		t.Fatalf("Exists after Delete: %v", err)
	}
	if exists {
		t.Fatal("the file still exists after Delete")
	}
	if _, err := b.Head("gone.txt"); !errors.Is(err, backends.NotFoundErr) {
		t.Fatalf("Head after Delete = %v, want %v", err, backends.NotFoundErr)
	}
}

func TestList(t *testing.T) {
	b := newTestBackend(t)

	names := []string{"a.txt", "b.txt"}
	for _, name := range names {
		if _, err := b.Put(name, strings.NewReader("content of "+name), time.Now().Add(time.Hour), "delete-k", ""); err != nil {
			t.Fatalf("Put(%q): %v", name, err)
		}
	}

	got, err := b.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	sort.Strings(got)
	if !reflect.DeepEqual(got, names) {
		t.Fatalf("List = %v, want %v", got, names)
	}
}

func TestSize(t *testing.T) {
	b := newTestBackend(t)

	content := "size me"
	if _, err := b.Put("k.txt", strings.NewReader(content), time.Now().Add(time.Hour), "delete-k", ""); err != nil {
		t.Fatalf("Put: %v", err)
	}

	size, err := b.Size("k.txt")
	if err != nil {
		t.Fatalf("Size: %v", err)
	}
	if size != int64(len(content)) {
		t.Fatalf("Size = %d, want %d", size, len(content))
	}

	if _, err := b.Size("missing.txt"); err == nil {
		t.Fatal("Size of a missing key returned no error")
	}
}

func TestPutOverwritesExistingKey(t *testing.T) {
	b := newTestBackend(t)

	firstExpiry := time.Now().Add(time.Hour).Truncate(time.Second)
	secondExpiry := time.Now().Add(2 * time.Hour).Truncate(time.Second)

	if _, err := b.Put("k.txt", strings.NewReader("first"), firstExpiry, "delete-1", "access-1"); err != nil {
		t.Fatalf("first Put: %v", err)
	}

	second := "second, longer"
	if _, err := b.Put("k.txt", strings.NewReader(second), secondExpiry, "delete-2", ""); err != nil {
		t.Fatalf("second Put: %v", err)
	}

	head, err := b.Head("k.txt")
	if err != nil {
		t.Fatalf("Head after overwrite: %v", err)
	}
	if head.Size != int64(len(second)) {
		t.Errorf("Size after overwrite = %d, want %d", head.Size, len(second))
	}
	if head.DeleteKey != "delete-2" {
		t.Errorf("DeleteKey after overwrite = %q, want %q", head.DeleteKey, "delete-2")
	}
	if head.AccessKey != "" {
		t.Errorf("AccessKey after overwrite = %q, want none", head.AccessKey)
	}
	if !head.Expiry.Equal(secondExpiry) {
		t.Errorf("Expiry after overwrite = %v, want %v", head.Expiry, secondExpiry)
	}

	_, f, err := b.Get("k.txt")
	if err != nil {
		t.Fatalf("Get after overwrite: %v", err)
	}
	defer f.Close()

	body, err := io.ReadAll(f)
	if err != nil {
		t.Fatalf("reading the overwritten file: %v", err)
	}
	if string(body) != second {
		t.Fatalf("body after overwrite = %q, want %q", body, second)
	}
}

func TestPutMetadataRoundtrip(t *testing.T) {
	b := newTestBackend(t)

	want := backends.Metadata{
		DeleteKey:    "delete-k",
		AccessKey:    "access-k",
		Sha256sum:    "6f8db599de986fab7a21625b7916589c",
		Mimetype:     "application/zip",
		Size:         1234,
		Expiry:       time.Unix(1700000000, 0),
		ArchiveFiles: []string{"a.txt", "dir/b.txt"},
	}

	if err := b.PutMetadata("k.zip", want); err != nil {
		t.Fatalf("PutMetadata: %v", err)
	}

	got, err := b.Head("k.zip")
	if err != nil {
		t.Fatalf("Head after PutMetadata: %v", err)
	}
	assertMetadataEqual(t, got, want, "Head after PutMetadata")
}

func TestServeFile(t *testing.T) {
	b := newTestBackend(t)
	content := "0123456789"

	if _, err := b.Put("k.txt", strings.NewReader(content), time.Now().Add(time.Hour), "delete-k", ""); err != nil {
		t.Fatalf("Put: %v", err)
	}

	t.Run("full response", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/k.txt", nil)

		if err := b.ServeFile("k.txt", w, req); err != nil {
			t.Fatalf("ServeFile: %v", err)
		}
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", w.Code)
		}
		if w.Body.String() != content {
			t.Fatalf("body = %q, want %q", w.Body.String(), content)
		}
		if got := w.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
			t.Fatalf("Content-Type = %q, want text/plain", got)
		}
	})

	t.Run("range request", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/k.txt", nil)
		req.Header.Set("Range", "bytes=2-5")

		if err := b.ServeFile("k.txt", w, req); err != nil {
			t.Fatalf("ServeFile: %v", err)
		}
		if w.Code != http.StatusPartialContent {
			t.Fatalf("status = %d, want 206", w.Code)
		}
		if w.Body.String() != "2345" {
			t.Fatalf("body = %q, want %q", w.Body.String(), "2345")
		}
		if got := w.Header().Get("Content-Range"); got != "bytes 2-5/10" {
			t.Fatalf("Content-Range = %q, want %q", got, "bytes 2-5/10")
		}
	})

	t.Run("metadata missing", func(t *testing.T) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/missing.txt", nil)

		err := b.ServeFile("missing.txt", w, req)
		if !errors.Is(err, backends.NotFoundErr) {
			t.Fatalf("ServeFile of a missing key = %v, want %v", err, backends.NotFoundErr)
		}
		// The backend reports the miss; writing the 404 is the caller's job
		// (fileserve.go does it), so nothing may be on the wire here.
		if w.Body.Len() != 0 {
			t.Fatalf("ServeFile wrote a body for a missing key: %q", w.Body.String())
		}
		if got := w.Header().Get("Content-Type"); got != "" {
			t.Fatalf("ServeFile set Content-Type %q for a missing key", got)
		}
	})

	t.Run("metadata present but file gone", func(t *testing.T) {
		if _, err := b.Put("gone.txt", strings.NewReader("gone"), time.Now().Add(time.Hour), "delete-k", ""); err != nil {
			t.Fatalf("Put: %v", err)
		}
		if err := os.Remove(filepath.Join(b.filesPath, "gone.txt")); err != nil {
			t.Fatalf("removing the file behind the metadata: %v", err)
		}

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/gone.txt", nil)

		// The backend reports the miss and writes nothing; the handler draws
		// the site's 404 page for it, like every other missing file.
		if err := b.ServeFile("gone.txt", w, req); !errors.Is(err, backends.NotFoundErr) {
			t.Fatalf("ServeFile with the file gone = %v, want %v", err, backends.NotFoundErr)
		}
		if w.Body.Len() != 0 {
			t.Fatalf("ServeFile wrote a body for a file that is gone: %q", w.Body.String())
		}
	})
}
