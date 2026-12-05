package localfs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/andreimarcu/linx-server/helpers"
)

// stagedUpload owns the temporary file a Stage wrote. Commit publishes those
// bytes under a name; Close discards them if Commit did not.
type stagedUpload struct {
	backend   LocalfsBackend
	file      *os.File
	name      string
	metadata  backends.Metadata
	protected bool
	// keepTemp is set once a journal names the staged file. If Commit fails
	// before the rename, Close then leaves the file for recovery instead of
	// removing it: the journal and the staged bytes must remain together.
	keepTemp bool

	mu   sync.Mutex
	done bool
}

var _ backends.StagedUpload = (*stagedUpload)(nil)

// Stage copies r to a temporary file before the caller takes any per-key lock.
// A protected upload is created 0600 from the first byte, so its content is
// never readable by another account while it is prepared; a public upload uses
// 0666 before the umask, as the legacy Put always did.
//
// The body is synced before Stage returns. Commit therefore only has to write
// the pending journal, rename the complete file and write the metadata while
// holding the lock.
func (b LocalfsBackend) Stage(ctx context.Context, r io.Reader, protected bool) (backends.StagedUpload, error) {
	if err := contextErr(ctx); err != nil {
		return nil, err
	}
	if r == nil {
		return nil, backends.FileEmptyError
	}

	mode := os.FileMode(0666)
	if protected {
		mode = 0600
	}

	f, err := newTemp(b.filesPath, uploadTempPrefix, mode)
	if err != nil {
		return nil, err
	}
	name := f.Name()
	keep := false
	defer func() {
		if !keep {
			f.Close()
			os.Remove(name)
		}
	}()

	mw := helpers.NewMetadataWriter(f)
	if _, err := helpers.CopyBuffered(mw, contextReader{ctx: ctx, r: r}); err != nil {
		return nil, err
	}
	m := mw.Metadata()
	if m.Size == 0 {
		return nil, backends.FileEmptyError
	}

	// Only an archive is read back to list what it holds.
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	m.ArchiveFiles, _ = helpers.ListArchiveFiles(m.Mimetype, m.Size, f)

	if protected {
		// Keep the mode exact regardless of how the temporary file was made.
		if err := f.Chmod(0600); err != nil {
			return nil, err
		}
	}
	if err := f.Sync(); err != nil {
		return nil, err
	}

	keep = true
	return &stagedUpload{
		backend:   b,
		file:      f,
		name:      name,
		metadata:  m,
		protected: protected,
	}, nil
}

// Commit publishes the staged bytes under key. The steps are ordered so a
// crash can never leave metadata describing bytes that were not published:
//
//  1. write a durable journal naming the staged file and the new record;
//  2. rename the complete staged file over key;
//  3. write the metadata, atomically and last;
//  4. remove the journal.
//
// If the process dies before 2, the staged temp still exists and recovery
// discards the journal and the staged bytes, leaving the old file and record
// untouched even when the bytes are identical and only the policy changed. If
// it dies between 2 and 3, the temp is gone and recovery confirms the content
// matches the journal before committing the record. If committing the record
// fails, the journal is kept and reads fail closed until recovery can finish
// it.
func (s *stagedUpload) Commit(ctx context.Context, key string, expiry time.Time, deleteKey, accessKey string) (backends.Metadata, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.done || s.file == nil {
		return backends.Metadata{}, errors.New("localfs: staged upload already closed")
	}
	if err := contextErr(ctx); err != nil {
		return s.metadata, err
	}
	m := s.metadata
	m.Expiry = expiry
	m.DeleteKey = deleteKey
	m.AccessKey = accessKey
	version, err := newVersion()
	if err != nil {
		return m, err
	}
	m.Version = version
	if m.ETag == "" {
		m.ETag = m.Sha256sum
	}

	filePath := path.Join(s.backend.filesPath, key)
	if s.protected || accessKey != "" {
		// Enforce the protected mode before publication even if the caller
		// staged a public file.
		if err := s.file.Chmod(0600); err != nil {
			return m, err
		}
	}

	release, err := s.backend.LockKey(key)
	if err != nil {
		return m, err
	}
	defer release()

	if err := contextErr(ctx); err != nil {
		return m, err
	}
	if err := s.backend.recoverPendingLocked(key); err != nil {
		return m, err
	}
	// Cleanup may have unlinked a temporary file that sat idle past its grace
	// period. Publishing it now would create metadata for bytes that are gone.
	if err := stillStored(s.name, s.file); err != nil {
		return m, err
	}

	if err := s.backend.writeJournalLocked(key, s.name, m); err != nil {
		// If the journal file itself was renamed into place but its directory
		// sync failed, the temp must stay for recovery to discard it.
		if _, ok, _ := s.backend.readJournal(key); ok {
			s.keepTemp = true
		}
		return m, err
	}
	s.keepTemp = true

	// Windows cannot rename a file this process still has open, so the
	// descriptor is closed after the last identity check and before the
	// rename. The bytes were already synced by Stage.
	if err := s.file.Close(); err != nil {
		return m, err
	}
	s.file = nil

	if err := os.Rename(s.name, filePath); err != nil {
		// The publication never happened. Remove its journal durably first;
		// only then may Close discard the staged file. If that removal fails,
		// leave the temp beside the journal so recovery can still pair them.
		if jerr := s.backend.removeJournal(key); jerr == nil {
			s.keepTemp = false
		}
		return m, err
	}

	// The journal is durable, but the rename is only crash durable once its
	// directory entry is synced. On failure the journal stays, so recovery can
	// finish the publication after the storage recovers.
	if err := syncDir(s.backend.filesPath); err != nil {
		return m, err
	}

	if err := s.backend.writeMetadataLocked(key, m); err != nil {
		// The bytes are published but the record is not. The journal stays so
		// the next reader recovers it; until then reads fail closed instead of
		// serving old metadata with new bytes.
		return m, err
	}

	// The metadata is durable: the publication is complete. Failing to remove
	// the journal is harmless because recovery is idempotent.
	_ = s.backend.removeJournal(key)

	s.keepTemp = false
	s.done = true
	return m, nil
}

// Close discards an unpublished staged file. A committed upload has already
// renamed it away, so this removes nothing then.
func (s *stagedUpload) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	name := s.name
	f := s.file
	s.file = nil
	s.done = true

	if f == nil && name == "" {
		return nil
	}

	var closeErr error
	if f != nil {
		// Close before remove: Windows refuses to remove an open file.
		closeErr = f.Close()
	}
	if s.keepTemp {
		// A journal names this file; recovery must see both halves of the
		// failed publication together.
		return closeErr
	}
	removeErr := os.Remove(name)
	if errors.Is(removeErr, fs.ErrNotExist) {
		removeErr = nil
	}
	return errors.Join(closeErr, removeErr)
}

// pendingJournal is the durable record of a publication between renaming its
// bytes and committing its metadata. Temp is a basename inside filesPath.
type pendingJournal struct {
	Key      string       `json:"key"`
	Temp     string       `json:"temp"`
	Metadata MetadataJSON `json:"metadata"`
}

// journalPath names the pending record for key. The key is hashed so a key can
// never escape the journal directory or collide with a stored name.
func (b LocalfsBackend) journalDir() string {
	return path.Join(b.metaPath, journalDirName)
}

func (b LocalfsBackend) journalPath(key string) string {
	return path.Join(b.journalDir(), keyID(key)+".json")
}

// writeJournalLocked makes the intended publication durable before any byte
// is renamed over the stored file. The caller holds the per-key lock.
func (b LocalfsBackend) writeJournalLocked(key, tempName string, m backends.Metadata) error {
	dir := b.journalDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// The directory entry must be durable even if a concurrent publication
	// created it a moment ago.
	if err := syncDir(b.metaPath); err != nil {
		return err
	}

	temp := path.Base(tempName)
	if temp == "." || temp == string(os.PathSeparator) || !strings.HasPrefix(temp, uploadTempPrefix) {
		return errors.New("localfs: staged file has an unsafe temporary name")
	}

	encoded, err := json.Marshal(pendingJournal{
		Key:      key,
		Temp:     temp,
		Metadata: metadataJSON(m),
	})
	if err != nil {
		return err
	}

	return writeFileAtomic(dir, journalTempPrefix, b.journalPath(key), 0600, encoded)
}

// readJournal returns the pending publication for key, if there is one. A
// journal that cannot be decoded fails closed: guessing could publish bytes
// the record does not describe.
func (b LocalfsBackend) readJournal(key string) (pendingJournal, bool, error) {
	encoded, err := os.ReadFile(b.journalPath(key))
	if errors.Is(err, fs.ErrNotExist) {
		return pendingJournal{}, false, nil
	} else if err != nil {
		return pendingJournal{}, false, err
	}

	journal := pendingJournal{}
	if err := json.Unmarshal(encoded, &journal); err != nil {
		return pendingJournal{}, false, fmt.Errorf("%w: pending journal: %v", backends.BadMetadata, err)
	}
	if journal.Key != key {
		return pendingJournal{}, false, fmt.Errorf("%w: pending journal names another key", backends.BadMetadata)
	}
	return journal, true, nil
}

// recoverPendingLocked finishes or discards a publication that a crash left
// behind. The staged temp is removed only by a successful rename, so its
// presence is the primary evidence:
//
//   - temp still there: the rename never happened. Discard the journal and the
//     staged bytes, even if the old and new bytes are identical and only the
//     policy (for example a password) changed. The old record stays.
//   - temp gone and the file matches the journal's size and checksum: the
//     rename happened, so commit the journal's metadata and remove the
//     journal.
//   - temp gone but the bytes do not match: keep the old record only if it
//     describes the bytes still present.
//
// Any I/O failure is returned, so the caller fails closed rather than serving
// a record that may describe other bytes.
func (b LocalfsBackend) recoverPendingLocked(key string) error {
	journal, ok, err := b.readJournal(key)
	if err != nil || !ok {
		return err
	}
	if !validStagedName(journal.Temp) {
		return fmt.Errorf("%w: pending journal has an unsafe staged name", backends.BadMetadata)
	}

	staged, err := b.stagedFileExists(journal.Temp)
	if err != nil {
		return err
	}
	if staged {
		// Remove the journal durably before the temp: if the journal were to
		// reappear after a crash while the temp was already gone, recovery
		// could mistake this for a completed rename.
		if err := b.removeJournal(key); err != nil {
			return err
		}
		b.discardStagedFile(journal.Temp)
		return nil
	}

	filePath := path.Join(b.filesPath, key)
	matches, err := fileMatchesMetadata(filePath, journal.Metadata.metadata())
	if err != nil {
		return err
	}
	if !matches {
		if _, err := os.Stat(filePath); errors.Is(err, fs.ErrNotExist) {
			return b.removeJournal(key)
		} else if err != nil {
			return err
		}
		previous, err := readMetadata(path.Join(b.metaPath, key))
		if err != nil {
			return err
		}
		previousMatches, err := fileMatchesMetadata(filePath, previous)
		if err != nil {
			return err
		}
		if !previousMatches {
			return backends.BadMetadata
		}
		return b.removeJournal(key)
	}

	// The bytes are present in the running filesystem, but sync the rename
	// before making the record durable: the record must never reach disk first.
	if err := syncDir(b.filesPath); err != nil {
		return err
	}
	if err := b.writeMetadataLocked(key, journal.Metadata.metadata()); err != nil {
		return err
	}
	// Recovery is idempotent; a leftover journal causes the same commit to be
	// written again on the next read rather than an error for a consistent
	// store.
	_ = b.removeJournal(key)
	return nil
}

func (b LocalfsBackend) stagedFileExists(temp string) (bool, error) {
	_, err := os.Stat(path.Join(b.filesPath, temp))
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func validStagedName(temp string) bool {
	return temp != "" && path.Base(temp) == temp && strings.HasPrefix(temp, uploadTempPrefix)
}

// removeJournal removes a pending record and makes that removal durable before
// its staged bytes may be removed. It reports the removal error so a caller
// can leave the temp in place and retry instead of creating an ambiguous state.
func (b LocalfsBackend) removeJournal(key string) error {
	err := os.Remove(b.journalPath(key))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return syncDir(b.journalDir())
}

// discardStagedFile removes the temporary file a journal refers to. The name
// has already been validated as a basename with the upload prefix; a failing
// or absent removal is left to cleanup's orphan grace period.
func (b LocalfsBackend) discardStagedFile(temp string) {
	if !validStagedName(temp) {
		return
	}
	_ = os.Remove(path.Join(b.filesPath, temp))
}

// fileMatchesMetadata reports whether the file at filePath has exactly the
// size and checksum the record describes. A missing file does not match; it is
// the crash-before-rename case, not an error.
func fileMatchesMetadata(filePath string, metadata backends.Metadata) (bool, error) {
	f, err := os.Open(filePath)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	if info.IsDir() || info.Size() != metadata.Size {
		return false, nil
	}
	if metadata.Sha256sum == "" {
		return false, nil
	}

	h := sha256.New()
	if _, err := helpers.CopyBuffered(h, f); err != nil {
		return false, err
	}
	return hex.EncodeToString(h.Sum(nil)) == metadata.Sha256sum, nil
}

// contextReader stops staging when the request is cancelled instead of
// writing bytes for a client that is gone.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c contextReader) Read(p []byte) (int, error) {
	if err := contextErr(c.ctx); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
