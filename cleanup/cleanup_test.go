package cleanup

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/andreimarcu/linx-server/backends/localfs"
)

// fakeCleanupBackend is an in-memory cleanupBackend used to pin the deletion
// policy: cleanup must decide from Head's outcome, the expiry and the age of
// a file without metadata alone.
type fakeCleanupBackend struct {
	listed     []string
	listErr    error
	metadata   map[string]backends.Metadata
	headErrors map[string]error
	deleted    []string
	deleteErr  map[string]error
	// modTimes is when each file was last written; a file left out is older
	// than any grace period.
	modTimes map[string]time.Time
	// lockErr fails LockKey for a key; onLock runs after the fake lock is
	// taken, to stand in for a publication that won the race just before it.
	lockErr map[string]error
	onLock  func(key string)
}

func (f *fakeCleanupBackend) List() ([]string, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.listed, nil
}

func (f *fakeCleanupBackend) Head(key string) (backends.Metadata, error) {
	if err, ok := f.headErrors[key]; ok {
		return backends.Metadata{}, err
	}
	if m, ok := f.metadata[key]; ok {
		return m, nil
	}
	return backends.Metadata{}, backends.NotFoundErr
}

func (f *fakeCleanupBackend) ModTime(key string) (time.Time, error) {
	if modified, ok := f.modTimes[key]; ok {
		return modified, nil
	}
	return time.Time{}, nil
}

func (f *fakeCleanupBackend) Delete(key string) error {
	if err, ok := f.deleteErr[key]; ok {
		return err
	}
	f.deleted = append(f.deleted, key)
	return nil
}

// The real backend decides under its per-key lock; the fake's lock is where a
// test can slot in a publication that must be seen by the decision.
func (f *fakeCleanupBackend) LockKey(key string) (func(), error) {
	if err, ok := f.lockErr[key]; ok {
		return nil, err
	}
	if f.onLock != nil {
		f.onLock(key)
	}
	return func() {}, nil
}

func (f *fakeCleanupBackend) HeadLocked(key string) (backends.Metadata, error) {
	return f.Head(key)
}

func (f *fakeCleanupBackend) ModTimeLocked(key string) (time.Time, error) {
	return f.ModTime(key)
}

func (f *fakeCleanupBackend) DeleteLocked(key string) error {
	return f.Delete(key)
}

func (f *fakeCleanupBackend) wasDeleted(key string) bool {
	for _, d := range f.deleted {
		if d == key {
			return true
		}
	}
	return false
}

func runFake(t *testing.T, backend *fakeCleanupBackend) (err error) {
	t.Helper()
	c := cleaner{backend: backend, noLogs: true}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("cleanup panicked instead of handling the error: %v", r)
		}
	}()
	return c.run()
}

// TestCleanupReturnsListError is the lead-13 regression test: a storage list
// failure must be returned, not panic, and must delete nothing.
func TestCleanupReturnsListError(t *testing.T) {
	listErr := errors.New("readdir: input/output error")
	backend := &fakeCleanupBackend{
		listErr:    listErr,
		metadata:   map[string]backends.Metadata{"expired.txt": {Expiry: time.Now().Add(-time.Hour)}},
		headErrors: map[string]error{},
		deleteErr:  map[string]error{},
	}

	err := runFake(t, backend)
	if !errors.Is(err, listErr) {
		t.Fatalf("Cleanup returned %v, expected %v", err, listErr)
	}
	if len(backend.deleted) != 0 {
		t.Fatalf("Cleanup deleted %v after a list error, expected nothing", backend.deleted)
	}
}

// TestCleanupSkipsOnHeadError pins the data-safety rule: an unreadable expiry
// is unknown, and an unknown expiry must never lead to a delete.
func TestCleanupSkipsOnHeadError(t *testing.T) {
	for _, headErr := range []error{
		backends.BadMetadata,
		errors.New("permission denied"),
		errors.New("input/output error"),
	} {
		t.Run(headErr.Error(), func(t *testing.T) {
			backend := &fakeCleanupBackend{
				listed:     []string{"keep.txt"},
				metadata:   map[string]backends.Metadata{},
				headErrors: map[string]error{"keep.txt": headErr},
				deleteErr:  map[string]error{},
			}

			if err := runFake(t, backend); err != nil {
				t.Fatalf("Cleanup returned unexpected error: %v", err)
			}
			if len(backend.deleted) != 0 {
				t.Fatalf("Cleanup deleted %v after Head failed with %v, expected it kept", backend.deleted, headErr)
			}
		})
	}
}

// TestCleanupDeletesExpired checks the known-expired case still deletes.
func TestCleanupDeletesExpired(t *testing.T) {
	backend := &fakeCleanupBackend{
		listed: []string{"expired.txt"},
		metadata: map[string]backends.Metadata{
			"expired.txt": {Expiry: time.Now().Add(-time.Hour)},
		},
		headErrors: map[string]error{},
		deleteErr:  map[string]error{},
	}

	if err := runFake(t, backend); err != nil {
		t.Fatalf("Cleanup returned unexpected error: %v", err)
	}
	if !backend.wasDeleted("expired.txt") {
		t.Fatalf("Cleanup did not delete the expired file, deleted %v", backend.deleted)
	}
}

// A publication that wins the race just before cleanup takes the per-key lock
// must be seen: the expiry decision is made after the lock, not from an earlier
// listing or an earlier Head.
func TestCleanupRechecksExpiryUnderLock(t *testing.T) {
	backend := &fakeCleanupBackend{
		listed: []string{"replaced.txt"},
		metadata: map[string]backends.Metadata{
			// The expired record cleanup would have seen before locking.
			"replaced.txt": {Expiry: time.Now().Add(-time.Hour)},
		},
		headErrors: map[string]error{},
		deleteErr:  map[string]error{},
	}
	backend.onLock = func(key string) {
		// The replacement stored new policy with a future expiry after the
		// listing but before cleanup's decision.
		backend.metadata[key] = backends.Metadata{Expiry: time.Now().Add(time.Hour)}
	}

	if err := runFake(t, backend); err != nil {
		t.Fatalf("Cleanup returned unexpected error: %v", err)
	}
	if len(backend.deleted) != 0 {
		t.Fatalf("Cleanup deleted %v instead of rechecking the replaced record", backend.deleted)
	}
}

// An orphan whose metadata appeared while cleanup waited for the lock must not
// be removed as an orphan.
func TestCleanupRechecksOrphanUnderLock(t *testing.T) {
	backend := &fakeCleanupBackend{
		listed:     []string{"late-metadata.txt"},
		metadata:   map[string]backends.Metadata{},
		headErrors: map[string]error{},
		deleteErr:  map[string]error{},
		modTimes:   map[string]time.Time{"late-metadata.txt": time.Now().Add(-2 * orphanGrace)},
	}
	backend.onLock = func(key string) {
		backend.metadata[key] = backends.Metadata{Expiry: time.Now().Add(time.Hour)}
	}

	if err := runFake(t, backend); err != nil {
		t.Fatalf("Cleanup returned unexpected error: %v", err)
	}
	if len(backend.deleted) != 0 {
		t.Fatalf("Cleanup removed %v as an orphan after its metadata was stored", backend.deleted)
	}
}

// A lock failure is a doubt, and a doubt never deletes.
func TestCleanupSkipsWhenLockFails(t *testing.T) {
	backend := &fakeCleanupBackend{
		listed: []string{"locked.txt"},
		metadata: map[string]backends.Metadata{
			"locked.txt": {Expiry: time.Now().Add(-time.Hour)},
		},
		headErrors: map[string]error{},
		deleteErr:  map[string]error{},
		lockErr:    map[string]error{"locked.txt": errors.New("lock busy")},
	}

	if err := runFake(t, backend); err != nil {
		t.Fatalf("Cleanup returned unexpected error: %v", err)
	}
	if len(backend.deleted) != 0 {
		t.Fatalf("Cleanup deleted %v after failing to take the lock", backend.deleted)
	}
}

// With the real backend, a replacement that publishes while cleanup waits for
// the per-key lock must be seen instead of the expired record cleanup listed.
func TestCleanupWaitsForLockAndRechecksRealStore(t *testing.T) {
	filesDir, metaDir, name := newStore(t)
	writeFile(t, filesDir, name, "old content")
	writeMetadata(t, metaDir, name, time.Now().Add(-time.Hour).Unix())

	backend := localfs.NewLocalfsBackend(metaDir, filesDir)
	release, err := backend.LockKey(name)
	if err != nil {
		t.Fatalf("LockKey: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- Cleanup(filesDir, metaDir, true) }()

	// The cleanup pass lists the expired record and blocks on the lock. A
	// replacement stores a future expiry before the lock is released.
	time.Sleep(50 * time.Millisecond)
	writeMetadata(t, metaDir, name, time.Now().Add(time.Hour).Unix())
	release()

	if err := <-done; err != nil {
		t.Fatalf("Cleanup returned unexpected error: %v", err)
	}
	if !exists(filepath.Join(filesDir, name)) {
		t.Fatal("Cleanup deleted a file replaced while it waited for the lock")
	}
}

// TestCleanupKeepsUnexpired checks future and never-expiring files survive.
func TestCleanupKeepsUnexpired(t *testing.T) {
	backend := &fakeCleanupBackend{
		listed: []string{"future.txt", "forever.txt"},
		metadata: map[string]backends.Metadata{
			"future.txt":  {Expiry: time.Now().Add(time.Hour)},
			"forever.txt": {Expiry: time.Unix(0, 0)},
		},
		headErrors: map[string]error{},
		deleteErr:  map[string]error{},
	}

	if err := runFake(t, backend); err != nil {
		t.Fatalf("Cleanup returned unexpected error: %v", err)
	}
	if len(backend.deleted) != 0 {
		t.Fatalf("Cleanup deleted %v, expected the unexpired files kept", backend.deleted)
	}
}

// TestCleanupDeletesOrphans keeps the pre-existing orphan behaviour: a stored
// file with no metadata at all can never be served and is removed.
func TestCleanupDeletesOrphans(t *testing.T) {
	backend := &fakeCleanupBackend{
		listed:     []string{"orphan.txt"},
		metadata:   map[string]backends.Metadata{},
		headErrors: map[string]error{},
		deleteErr:  map[string]error{},
		modTimes:   map[string]time.Time{"orphan.txt": time.Now().Add(-2 * orphanGrace)},
	}

	if err := runFake(t, backend); err != nil {
		t.Fatalf("Cleanup returned unexpected error: %v", err)
	}
	if !backend.wasDeleted("orphan.txt") {
		t.Fatalf("Cleanup did not delete the orphan file, deleted %v", backend.deleted)
	}
}

// A file that has only just been stored has no metadata for a moment, and an
// upload still arriving lives in a temporary file that never gets one. Neither
// may be removed while it is young.
func TestCleanupKeepsYoungFilesWithoutMetadata(t *testing.T) {
	now := time.Now()
	backend := &fakeCleanupBackend{
		listed:   []string{"just-stored.txt", ".linx-upload-abc", "old-orphan.txt"},
		metadata: map[string]backends.Metadata{},
		modTimes: map[string]time.Time{
			"just-stored.txt":  now,
			".linx-upload-abc": now.Add(-orphanGrace + time.Minute),
			"old-orphan.txt":   now.Add(-orphanGrace - time.Minute),
		},
	}

	if err := runFake(t, backend); err != nil {
		t.Fatalf("Cleanup returned unexpected error: %v", err)
	}
	if !backend.wasDeleted("old-orphan.txt") {
		t.Fatalf("Cleanup did not delete the old orphan, deleted %v", backend.deleted)
	}
	if len(backend.deleted) != 1 {
		t.Fatalf("Cleanup removed a file that may still be an upload in progress: %v", backend.deleted)
	}
}

// TestCleanupDeleteErrorKeepsGoing checks one failing delete does not abort
// the pass or count as a listing failure.
func TestCleanupDeleteErrorKeepsGoing(t *testing.T) {
	backend := &fakeCleanupBackend{
		listed: []string{"a.txt", "b.txt"},
		metadata: map[string]backends.Metadata{
			"a.txt": {Expiry: time.Now().Add(-time.Hour)},
			"b.txt": {Expiry: time.Now().Add(-time.Hour)},
		},
		headErrors: map[string]error{},
		deleteErr:  map[string]error{"a.txt": errors.New("device busy")},
	}

	if err := runFake(t, backend); err != nil {
		t.Fatalf("Cleanup returned unexpected error: %v", err)
	}
	if !backend.wasDeleted("b.txt") {
		t.Fatalf("Cleanup stopped after a delete error, deleted %v", backend.deleted)
	}
}

// TestCleanupMissingMetaDirDeletesNothing guards the exported entry point: a
// metadata directory that cannot be read would make every file look like an
// orphan, so the pass must fail without touching the file store.
func TestCleanupMissingMetaDirDeletesNothing(t *testing.T) {
	root := t.TempDir()
	filesDir := filepath.Join(root, "files")
	metaDir := filepath.Join(root, "meta")

	if err := os.Mkdir(filesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filesDir, "userdata.txt"), []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	// metaDir is deliberately absent.

	if err := Cleanup(filesDir, metaDir, true); err == nil {
		t.Fatal("Cleanup returned nil for a missing metadata directory, expected an error")
	}
	if _, err := os.Stat(filepath.Join(filesDir, "userdata.txt")); err != nil {
		t.Fatalf("Cleanup deleted a file because the metadata directory was missing: %v", err)
	}
}

// TestCleanupListErrorDoesNotPanic uses the real localfs backend so the panic
// removed from Cleanup is exercised end to end: filesDir is a regular file, so
// ReadDir fails.
func TestCleanupListErrorDoesNotPanic(t *testing.T) {
	root := t.TempDir()
	filesDir := filepath.Join(root, "files-is-a-file")
	metaDir := filepath.Join(root, "meta")

	if err := os.WriteFile(filesDir, []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(metaDir, 0o700); err != nil {
		t.Fatal(err)
	}

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("Cleanup panicked on a list error: %v", r)
		}
	}()

	if err := Cleanup(filesDir, metaDir, true); err == nil {
		t.Fatal("Cleanup returned nil when the files directory could not be listed, expected an error")
	}
}

// TestCleanupCorruptMetadataKeepsFile is the plans/003 data-loss regression
// test against the real backend: metadata that cannot be decoded must not be
// treated as expired.
func TestCleanupCorruptMetadataKeepsFile(t *testing.T) {
	filesDir, metaDir, name := newStore(t)
	writeFile(t, filesDir, name, "irreplaceable content")
	writeFile(t, metaDir, name, "garbage")

	if err := Cleanup(filesDir, metaDir, true); err != nil {
		t.Fatalf("Cleanup returned unexpected error: %v", err)
	}
	if !exists(filepath.Join(filesDir, name)) {
		t.Fatal("Cleanup deleted a file whose metadata was corrupt")
	}
	if !exists(filepath.Join(metaDir, name)) {
		t.Fatal("Cleanup deleted corrupt metadata it should have left in place")
	}
}

// TestCleanupDeletesOrphanFileRemovesIt uses the real backend so the whole
// orphan path is pinned: a stored file that has lacked metadata for longer
// than the grace period is removed.
func TestCleanupDeletesOrphanFileRemovesIt(t *testing.T) {
	filesDir, metaDir, name := newStore(t)
	writeFile(t, filesDir, name, "orphaned content")
	ageFile(t, filepath.Join(filesDir, name), 2*orphanGrace)

	if err := Cleanup(filesDir, metaDir, true); err != nil {
		t.Fatalf("Cleanup returned unexpected error: %v", err)
	}
	if exists(filepath.Join(filesDir, name)) {
		t.Fatal("Cleanup did not delete the orphaned file")
	}
}

// A file stored a moment ago, or the temporary file of an upload still being
// written, is kept by a cleanup pass that runs meanwhile.
func TestCleanupKeepsRecentFilesWithoutMetadata(t *testing.T) {
	filesDir, metaDir, name := newStore(t)
	writeFile(t, filesDir, name, "stored a moment ago, its metadata not written yet")
	writeFile(t, filesDir, ".linx-upload-0123456789abcdef", "an upload still arriving")

	if err := Cleanup(filesDir, metaDir, true); err != nil {
		t.Fatalf("Cleanup returned unexpected error: %v", err)
	}
	if !exists(filepath.Join(filesDir, name)) {
		t.Fatal("Cleanup removed a file that was only just stored")
	}
	if !exists(filepath.Join(filesDir, ".linx-upload-0123456789abcdef")) {
		t.Fatal("Cleanup removed the temporary file of an upload in progress")
	}

	// Once it has sat there for longer than the grace period, the leftover
	// temporary file of an interrupted upload goes.
	ageFile(t, filepath.Join(filesDir, ".linx-upload-0123456789abcdef"), 2*orphanGrace)
	if err := Cleanup(filesDir, metaDir, true); err != nil {
		t.Fatalf("Cleanup returned unexpected error: %v", err)
	}
	if exists(filepath.Join(filesDir, ".linx-upload-0123456789abcdef")) {
		t.Fatal("Cleanup did not remove the stale temporary file")
	}
	if !exists(filepath.Join(filesDir, name)) {
		t.Fatal("Cleanup removed a file while removing a stale temporary file")
	}
}

// ageFile moves a file's timestamps into the past by age.
func ageFile(t *testing.T, path string, age time.Duration) {
	t.Helper()

	past := time.Now().Add(-age)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatalf("setting the age of %s: %v", path, err)
	}
}

// TestCleanupExpiredDeletesBoth checks a readable, expired entry is removed.
func TestCleanupExpiredDeletesBoth(t *testing.T) {
	filesDir, metaDir, name := newStore(t)
	writeFile(t, filesDir, name, "old content")
	writeMetadata(t, metaDir, name, time.Now().Add(-time.Hour).Unix())

	if err := Cleanup(filesDir, metaDir, true); err != nil {
		t.Fatalf("Cleanup returned unexpected error: %v", err)
	}
	if exists(filepath.Join(filesDir, name)) || exists(filepath.Join(metaDir, name)) {
		t.Fatal("Cleanup did not delete an expired file and its metadata")
	}
}

// TestCleanupNeverExpireKeepsFile checks expiry 0 decodes to NeverExpire.
func TestCleanupNeverExpireKeepsFile(t *testing.T) {
	filesDir, metaDir, name := newStore(t)
	writeFile(t, filesDir, name, "content")
	writeMetadata(t, metaDir, name, 0)

	if err := Cleanup(filesDir, metaDir, true); err != nil {
		t.Fatalf("Cleanup returned unexpected error: %v", err)
	}
	if !exists(filepath.Join(filesDir, name)) {
		t.Fatal("Cleanup deleted a never-expiring file")
	}
}

// TestPeriodicCleanupSurvivesListErrors is the other half of the lead-13
// regression: a failing listing must not kill the background goroutine. Before
// the fix, the panic here terminated the whole test process.
func TestPeriodicCleanupSurvivesListErrors(t *testing.T) {
	root := t.TempDir()
	filesDir := filepath.Join(root, "files-is-a-file")
	metaDir := filepath.Join(root, "meta")

	if err := os.WriteFile(filesDir, []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(metaDir, 0o700); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		PeriodicCleanup(5*time.Millisecond, filesDir, metaDir, true)
	}()

	// Several ticks would have fired by now; an unrecovered panic in the
	// goroutine would have ended the test binary instead of reaching this line.
	time.Sleep(50 * time.Millisecond)

	select {
	case <-done:
		t.Fatal("PeriodicCleanup returned after a list error, expected it to keep ticking")
	default:
	}
}

// TestPeriodicCleanupIgnoresNonPositiveInterval checks a zero interval cannot
// panic the way time.NewTicker would.
func TestPeriodicCleanupIgnoresNonPositiveInterval(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("PeriodicCleanup panicked on a non-positive interval: %v", r)
		}
	}()

	root := t.TempDir()
	PeriodicCleanup(0, filepath.Join(root, "files"), filepath.Join(root, "meta"), true)
}

func newStore(t *testing.T) (filesDir, metaDir, name string) {
	t.Helper()
	root := t.TempDir()
	filesDir = filepath.Join(root, "files")
	metaDir = filepath.Join(root, "meta")
	if err := os.Mkdir(filesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(metaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return filesDir, metaDir, "sample.txt"
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeMetadata(t *testing.T, metaDir, name string, expiry int64) {
	t.Helper()
	content := `{"delete_key":"dk","sha256sum":"aa","mimetype":"text/plain; charset=utf-8","size":7,"expiry":` +
		strconv.FormatInt(expiry, 10) + `}`
	writeFile(t, metaDir, name, content)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
