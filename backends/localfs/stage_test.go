package localfs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/andreimarcu/linx-server/backends"
)

// stageForTest stages content and returns the concrete upload so a test can
// simulate a crash between Commit's publication steps.
func stageForTest(t *testing.T, b LocalfsBackend, content string, protected bool) *stagedUpload {
	t.Helper()

	staged, err := b.Stage(context.Background(), strings.NewReader(content), protected)
	if err != nil {
		t.Fatalf("Stage: %v", err)
	}
	return staged.(*stagedUpload)
}

// crashWithoutCommit drops the descriptor without removing the temporary file,
// as a process death would. It is not Close: Close also deletes the file.
func (s *stagedUpload) crashWithoutCommit(t *testing.T) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file != nil {
		if err := s.file.Close(); err != nil {
			t.Fatalf("closing the staged file: %v", err)
		}
		s.file = nil
	}
	s.done = true
}

// A protected upload must be unreadable by other accounts from the moment the
// spool file exists, not only after its policy record is written.
func TestStageProtectedSpoolIsPrivateFromCreation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not expose Unix permission bits")
	}

	b := newTestBackend(t)
	staged := stageForTest(t, b, "secret", true)
	defer staged.Close()

	info, err := os.Stat(staged.name)
	if err != nil {
		t.Fatalf("stat staged file: %v", err)
	}
	if got := info.Mode().Perm(); got != 0600 {
		t.Fatalf("staged protected file mode = %o, want 0600", got)
	}

	if _, err := staged.Commit(context.Background(), "secret.txt", expiryHour(), "dk", "ak"); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	info, err = os.Stat(filepath.Join(b.filesPath, "secret.txt"))
	if err != nil {
		t.Fatalf("stat published file: %v", err)
	}
	if got := info.Mode().Perm(); got != 0600 {
		t.Fatalf("published protected file mode = %o, want 0600", got)
	}
}

// A public upload keeps the legacy public mode, while an access key on Commit
// still forces the published file private.
func TestCommitEnforcesProtectedMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not expose Unix permission bits")
	}

	b := newTestBackend(t)

	public := stageForTest(t, b, "public", false)
	if _, err := public.Commit(context.Background(), "public.txt", expiryHour(), "dk", ""); err != nil {
		t.Fatalf("Commit public: %v", err)
	}
	info, err := os.Stat(filepath.Join(b.filesPath, "public.txt"))
	if err != nil {
		t.Fatalf("stat public file: %v", err)
	}
	if info.Mode().Perm()&0600 != 0600 {
		t.Fatalf("public file mode = %o, want owner read/write", info.Mode().Perm())
	}

	// Staged public, but the commit carries an access key: publication must
	// not expose it.
	keyed := stageForTest(t, b, "keyed", false)
	if _, err := keyed.Commit(context.Background(), "keyed.txt", expiryHour(), "dk", "ak"); err != nil {
		t.Fatalf("Commit keyed: %v", err)
	}
	info, err = os.Stat(filepath.Join(b.filesPath, "keyed.txt"))
	if err != nil {
		t.Fatalf("stat keyed file: %v", err)
	}
	if got := info.Mode().Perm(); got != 0600 {
		t.Fatalf("published file with access key mode = %o, want 0600", got)
	}
}

func expiryHour() time.Time {
	return time.Now().Add(time.Hour).Truncate(time.Second)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Every publication gets a new generation token, including a replacement of
// the same key.
func TestCommitAssignsFreshVersion(t *testing.T) {
	b := newTestBackend(t)

	first, err := b.Put("k.txt", strings.NewReader("one"), expiryHour(), "dk", "")
	if err != nil {
		t.Fatalf("first Put: %v", err)
	}
	second, err := b.Put("k.txt", strings.NewReader("two"), expiryHour(), "dk", "")
	if err != nil {
		t.Fatalf("second Put: %v", err)
	}

	if first.Version == "" || second.Version == "" {
		t.Fatalf("versions must not be empty: %q, %q", first.Version, second.Version)
	}
	if first.Version == second.Version {
		t.Fatalf("replacement reused version %q", first.Version)
	}

	head, err := b.Head("k.txt")
	if err != nil {
		t.Fatalf("Head: %v", err)
	}
	if head.Version != second.Version {
		t.Fatalf("Head version = %q, want the latest %q", head.Version, second.Version)
	}
}

// A read authorized against an old record must not return replacement bytes.
func TestGetVersionRejectsStaleRecord(t *testing.T) {
	b := newTestBackend(t)

	if _, err := b.Put("k.txt", strings.NewReader("old bytes"), expiryHour(), "dk", ""); err != nil {
		t.Fatalf("Put old: %v", err)
	}
	stale, err := b.Head("k.txt")
	if err != nil {
		t.Fatalf("Head old: %v", err)
	}

	if _, err := b.Put("k.txt", strings.NewReader("new bytes"), expiryHour(), "dk", ""); err != nil {
		t.Fatalf("Put new: %v", err)
	}
	current, err := b.Head("k.txt")
	if err != nil {
		t.Fatalf("Head new: %v", err)
	}

	if _, err := b.GetVersion(context.Background(), "k.txt", stale); !errors.Is(err, backends.ErrVersionChanged) {
		t.Fatalf("GetVersion with a stale record = %v, want %v", err, backends.ErrVersionChanged)
	}

	f, err := b.GetVersion(context.Background(), "k.txt", current)
	if err != nil {
		t.Fatalf("GetVersion with the current record: %v", err)
	}
	defer f.Close()
	body, err := io.ReadAll(f)
	if err != nil {
		t.Fatalf("reading GetVersion: %v", err)
	}
	if string(body) != "new bytes" {
		t.Fatalf("GetVersion body = %q, want replacement bytes", body)
	}

	w := httptest.NewRecorder()
	if err := b.ServeVersion("k.txt", stale, w, httptest.NewRequest(http.MethodGet, "/k.txt", nil)); !errors.Is(err, backends.ErrVersionChanged) {
		t.Fatalf("ServeVersion with a stale record = %v, want %v", err, backends.ErrVersionChanged)
	}
	if w.Body.Len() != 0 {
		t.Fatalf("ServeVersion wrote %q for a stale record", w.Body.String())
	}

	w = httptest.NewRecorder()
	if err := b.ServeVersion("k.txt", current, w, httptest.NewRequest(http.MethodGet, "/k.txt", nil)); err != nil {
		t.Fatalf("ServeVersion: %v", err)
	}
	if w.Body.String() != "new bytes" {
		t.Fatalf("ServeVersion body = %q, want replacement bytes", w.Body.String())
	}
}

// Records written before Version existed must still be readable, and the
// fallback comparison must still notice a replacement that kept the same
// record shape.
func TestGetVersionSupportsLegacyRecord(t *testing.T) {
	b := newTestBackend(t)
	content := "legacy bytes"
	sum := sha256.Sum256([]byte(content))
	sumHex := hex.EncodeToString(sum[:])

	if err := os.WriteFile(filepath.Join(b.filesPath, "legacy.txt"), []byte(content), 0600); err != nil {
		t.Fatalf("writing legacy file: %v", err)
	}
	record := `{"delete_key":"dk","sha256sum":"` + sumHex +
		`","mimetype":"text/plain; charset=utf-8","size":12,"expiry":0}`
	if err := os.WriteFile(filepath.Join(b.metaPath, "legacy.txt"), []byte(record), 0600); err != nil {
		t.Fatalf("writing legacy record: %v", err)
	}

	expected, err := b.Head("legacy.txt")
	if err != nil {
		t.Fatalf("Head legacy: %v", err)
	}
	if expected.Version != "" {
		t.Fatalf("legacy record unexpectedly has version %q", expected.Version)
	}

	f, err := b.GetVersion(context.Background(), "legacy.txt", expected)
	if err != nil {
		t.Fatalf("GetVersion legacy: %v", err)
	}
	body, err := io.ReadAll(f)
	f.Close()
	if err != nil {
		t.Fatalf("reading legacy file: %v", err)
	}
	if string(body) != content {
		t.Fatalf("legacy body = %q, want %q", body, content)
	}

	// Replace the file through the backend. The new publication carries a
	// Version, so the legacy record the caller authorized is detectably stale.
	if _, err := b.Put("legacy.txt", strings.NewReader("other bytes!"), expiryHour(), "dk", ""); err != nil {
		t.Fatalf("replacing legacy file: %v", err)
	}
	if _, err := b.GetVersion(context.Background(), "legacy.txt", expected); !errors.Is(err, backends.ErrVersionChanged) {
		t.Fatalf("GetVersion legacy after a replacement = %v, want %v", err, backends.ErrVersionChanged)
	}
}

// A record update that changes authorization or policy without changing the
// bytes is still a different record from the one the caller checked.
func TestGetVersionRejectsMetadataOnlyChange(t *testing.T) {
	b := newTestBackend(t)
	if _, err := b.Put("k.txt", strings.NewReader("content"), expiryHour(), "old-dk", ""); err != nil {
		t.Fatalf("Put: %v", err)
	}
	expected, err := b.Head("k.txt")
	if err != nil {
		t.Fatalf("Head: %v", err)
	}

	updated := expected
	updated.AccessKey = "now-protected"
	if err := b.PutMetadata("k.txt", updated); err != nil {
		t.Fatalf("PutMetadata: %v", err)
	}

	if _, err := b.GetVersion(context.Background(), "k.txt", expected); !errors.Is(err, backends.ErrVersionChanged) {
		t.Fatalf("GetVersion after a metadata-only change = %v, want %v", err, backends.ErrVersionChanged)
	}
	// The updated record is internally consistent and can be read.
	current, err := b.Head("k.txt")
	if err != nil {
		t.Fatalf("Head after update: %v", err)
	}
	f, err := b.GetVersion(context.Background(), "k.txt", current)
	if err != nil {
		t.Fatalf("GetVersion with the updated record: %v", err)
	}
	f.Close()
}

// A crash before the rename must leave the old policy alone even when the
// staged bytes are identical: only the password changed, and it was never
// published.
func TestRecoveryDiscardsIdenticalBodyBeforeRename(t *testing.T) {
	b := newTestBackend(t)
	const content = "identical bytes"

	oldExpiry := expiryHour()
	if _, err := b.Put("k.txt", strings.NewReader(content), oldExpiry, "old-dk", "old-password"); err != nil {
		t.Fatalf("Put old: %v", err)
	}
	oldHead, err := b.Head("k.txt")
	if err != nil {
		t.Fatalf("Head old: %v", err)
	}

	staged := stageForTest(t, b, content, true)
	m := staged.metadata
	m.Expiry = oldExpiry.Add(time.Hour)
	m.DeleteKey = "new-dk"
	m.AccessKey = "new-password"
	m.Version = "new-generation"
	m.ETag = m.Sha256sum

	release, err := b.LockKey("k.txt")
	if err != nil {
		t.Fatalf("LockKey: %v", err)
	}
	if err := b.writeJournalLocked("k.txt", staged.name, m); err != nil {
		t.Fatalf("writeJournalLocked: %v", err)
	}
	staged.crashWithoutCommit(t)
	release()

	head, err := b.Head("k.txt")
	if err != nil {
		t.Fatalf("Head after recovery: %v", err)
	}
	if head.Version != oldHead.Version {
		t.Fatalf("recovery applied the unpublished generation %q over %q", head.Version, oldHead.Version)
	}
	if head.AccessKey != "old-password" || head.DeleteKey != "old-dk" {
		t.Fatalf("recovery applied the unpublished policy: %+v", head)
	}
	if exists(staged.name) {
		t.Fatal("recovery left the never-published staged file behind")
	}
	if exists(filepath.Join(b.journalDir(), keyID("k.txt")+".json")) {
		t.Fatal("recovery left its journal behind")
	}
}

// A crash between renaming the bytes and committing the record must be
// recovered from the bytes actually on disk.
func TestRecoversPublicationAfterRenameBeforeMetadata(t *testing.T) {
	b := newTestBackend(t)
	staged := stageForTest(t, b, "published before crash", true)

	m := staged.metadata
	m.Expiry = expiryHour()
	m.DeleteKey = "dk"
	m.Version = "crash-generation"
	m.ETag = m.Sha256sum

	release, err := b.LockKey("crash.txt")
	if err != nil {
		t.Fatalf("LockKey: %v", err)
	}
	if err := b.writeJournalLocked("crash.txt", staged.name, m); err != nil {
		t.Fatalf("writeJournalLocked: %v", err)
	}
	staged.crashWithoutCommit(t)
	if err := os.Rename(staged.name, filepath.Join(b.filesPath, "crash.txt")); err != nil {
		t.Fatalf("simulating the content rename: %v", err)
	}
	release()

	head, err := b.Head("crash.txt")
	if err != nil {
		t.Fatalf("Head after recovery: %v", err)
	}
	if head.Version != "crash-generation" {
		t.Fatalf("recovered version = %q, want crash-generation", head.Version)
	}
	if _, f, err := b.Get("crash.txt"); err != nil {
		t.Fatalf("Get after recovery: %v", err)
	} else {
		body, readErr := io.ReadAll(f)
		f.Close()
		if readErr != nil || string(body) != "published before crash" {
			t.Fatalf("recovered body = %q, err %v", body, readErr)
		}
	}
	if exists(filepath.Join(b.journalDir(), keyID("crash.txt")+".json")) {
		t.Fatal("recovery left its journal behind")
	}
}

// A crash before the rename must leave the old file and record alone and
// discard the staged replacement.
func TestRecoveryDiscardsJournalBeforeRename(t *testing.T) {
	b := newTestBackend(t)

	oldExpiry := expiryHour()
	if _, err := b.Put("k.txt", strings.NewReader("old content"), oldExpiry, "old-dk", ""); err != nil {
		t.Fatalf("Put old: %v", err)
	}
	oldHead, err := b.Head("k.txt")
	if err != nil {
		t.Fatalf("Head old: %v", err)
	}

	staged := stageForTest(t, b, "replacement never published", false)
	m := staged.metadata
	m.Expiry = expiryHour().Add(time.Hour)
	m.DeleteKey = "new-dk"
	m.Version = "never-published"

	release, err := b.LockKey("k.txt")
	if err != nil {
		t.Fatalf("LockKey: %v", err)
	}
	if err := b.writeJournalLocked("k.txt", staged.name, m); err != nil {
		t.Fatalf("writeJournalLocked: %v", err)
	}
	staged.crashWithoutCommit(t)
	release()

	head, err := b.Head("k.txt")
	if err != nil {
		t.Fatalf("Head after recovery: %v", err)
	}
	if head.Version != oldHead.Version || head.DeleteKey != "old-dk" {
		t.Fatalf("recovery changed the old record: %+v", head)
	}
	_, f, err := b.Get("k.txt")
	if err != nil {
		t.Fatalf("Get old after recovery: %v", err)
	}
	body, _ := io.ReadAll(f)
	f.Close()
	if string(body) != "old content" {
		t.Fatalf("body after recovery = %q, want the old content", body)
	}
	if exists(staged.name) {
		t.Fatal("recovery left the never-published staged file behind")
	}
	if exists(filepath.Join(b.journalDir(), keyID("k.txt")+".json")) {
		t.Fatal("recovery left the discarded journal behind")
	}
}

// If the metadata commit fails after the rename, reads must fail closed until
// the journal can be committed, never serve the old record with new bytes.
func TestCommitMetadataFailureFailsClosedThenRecovers(t *testing.T) {
	b := newTestBackend(t)

	// A directory at the metadata target makes the atomic record rename fail
	// after the content rename has already happened.
	metaTarget := filepath.Join(b.metaPath, "k.txt")
	if err := os.Mkdir(metaTarget, 0700); err != nil {
		t.Fatalf("blocking the metadata target: %v", err)
	}

	staged := stageForTest(t, b, "new bytes", false)
	m, err := staged.Commit(context.Background(), "k.txt", expiryHour(), "dk", "")
	if err == nil {
		t.Fatal("Commit unexpectedly succeeded while the metadata target was blocked")
	}
	staged.Close()

	if !exists(filepath.Join(b.filesPath, "k.txt")) {
		t.Fatal("Commit did not publish the bytes before the metadata failure")
	}
	if !exists(filepath.Join(b.journalDir(), keyID("k.txt")+".json")) {
		t.Fatal("Commit did not leave a journal for the failed metadata commit")
	}

	if _, headErr := b.Head("k.txt"); headErr == nil {
		t.Fatal("Head succeeded after an uncommittable publication, want a fail-closed error")
	} else if errors.Is(headErr, backends.NotFoundErr) {
		t.Fatalf("Head failed closed as NotFound (%v) instead of reporting the pending state", headErr)
	}

	// Once the obstruction is removed, the next read completes the commit.
	if err := os.Remove(metaTarget); err != nil {
		t.Fatalf("unblocking the metadata target: %v", err)
	}
	head, err := b.Head("k.txt")
	if err != nil {
		t.Fatalf("Head after recovery: %v", err)
	}
	if head.Version != m.Version {
		t.Fatalf("recovered version = %q, want %q", head.Version, m.Version)
	}
	if exists(filepath.Join(b.journalDir(), keyID("k.txt")+".json")) {
		t.Fatal("recovery left its journal behind")
	}
}

// A failure to create the metadata temporary file must be returned, not turn
// into a nil dereference.
func TestMetadataTempCreationErrorIsReturned(t *testing.T) {
	b := newTestBackend(t)
	if _, err := b.Put("k.txt", strings.NewReader("content"), expiryHour(), "dk", ""); err != nil {
		t.Fatalf("Put: %v", err)
	}

	oldNewTemp := newTemp
	newTemp = func(string, string, os.FileMode) (*os.File, error) {
		return nil, errors.New("injected temporary-file failure")
	}
	defer func() { newTemp = oldNewTemp }()

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("PutMetadata panicked on a temporary-file failure: %v", r)
		}
	}()

	err := b.PutMetadata("k.txt", backends.Metadata{Size: 1, Version: "v2"})
	if err == nil || !strings.Contains(err.Error(), "injected temporary-file failure") {
		t.Fatalf("PutMetadata = %v, want the temporary-file failure", err)
	}
}

// LockKey must serialize one key and never leave the file lock unreleased.
func TestLockKeySerializesSameKey(t *testing.T) {
	b := newTestBackend(t)

	unlock, err := b.LockKey("k.txt")
	if err != nil {
		t.Fatalf("LockKey: %v", err)
	}

	acquired := make(chan struct{})
	go func() {
		second, err := b.LockKey("k.txt")
		if err != nil {
			t.Errorf("second LockKey: %v", err)
			close(acquired)
			return
		}
		second()
		close(acquired)
	}()

	select {
	case <-acquired:
		t.Fatal("LockKey did not serialize two holders of the same key")
	case <-time.After(100 * time.Millisecond):
	}

	unlock()
	select {
	case <-acquired:
	case <-time.After(10 * time.Second):
		t.Fatal("LockKey stayed locked after unlock")
	}

	// A released lock can be taken again.
	again, err := b.LockKey("k.txt")
	if err != nil {
		t.Fatalf("LockKey after release: %v", err)
	}
	again()
}

// Get must return metadata and bytes from the same generation even while a
// replacement is publishing the same key.
func TestGetMetadataMatchesBytesDuringReplacement(t *testing.T) {
	b := newTestBackend(t)
	if _, err := b.Put("k.txt", strings.NewReader("generation zero"), expiryHour(), "dk", ""); err != nil {
		t.Fatalf("initial Put: %v", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 20; i++ {
			_, err := b.Put("k.txt", strings.NewReader("replacement generation"), expiryHour(), "dk", "")
			if err != nil {
				t.Errorf("replacement Put: %v", err)
				return
			}
		}
	}()

	for {
		select {
		case <-done:
			return
		default:
		}

		metadata, f, err := b.Get("k.txt")
		if err != nil {
			t.Fatalf("Get during replacement: %v", err)
		}
		body, readErr := io.ReadAll(f)
		f.Close()
		if readErr != nil {
			t.Fatalf("reading during replacement: %v", readErr)
		}
		sum := sha256.Sum256(body)
		if metadata.Sha256sum != hex.EncodeToString(sum[:]) {
			t.Fatalf("metadata sha %q does not match the %d bytes read", metadata.Sha256sum, len(body))
		}
	}
}
