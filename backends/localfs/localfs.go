package localfs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"slices"
	"time"

	"github.com/andreimarcu/linx-server/backends"
)

// Prefixes of the temporary files an upload and a metadata record are
// written to first when they replace what is already stored under a name.
const (
	uploadTempPrefix  = ".linx-upload-"
	metaTempPrefix    = ".linx-meta-"
	journalTempPrefix = ".linx-journal-"
)

type LocalfsBackend struct {
	metaPath  string
	filesPath string
}

// The concrete backend must keep serving the legacy interfaces while also
// offering staging and version-bound reads. Compile-time checks keep the two
// contracts from drifting apart.
var (
	_ backends.StorageBackend     = LocalfsBackend{}
	_ backends.MetaStorageBackend = LocalfsBackend{}
	_ backends.StagingBackend     = LocalfsBackend{}
	_ backends.VersionedBackend   = LocalfsBackend{}
)

type MetadataJSON struct {
	DeleteKey    string   `json:"delete_key"`
	AccessKey    string   `json:"access_key,omitempty"`
	Sha256sum    string   `json:"sha256sum"`
	Mimetype     string   `json:"mimetype"`
	Size         int64    `json:"size"`
	Expiry       int64    `json:"expiry"`
	ArchiveFiles []string `json:"archive_files,omitempty"`
	// Version is the generation a publication assigned. Records written by an
	// older version of the server have none, and are still accepted.
	Version string `json:"version,omitempty"`
	ETag    string `json:"etag,omitempty"`
}

func metadataJSON(m backends.Metadata) MetadataJSON {
	return MetadataJSON{
		DeleteKey:    m.DeleteKey,
		AccessKey:    m.AccessKey,
		Mimetype:     m.Mimetype,
		ArchiveFiles: m.ArchiveFiles,
		Sha256sum:    m.Sha256sum,
		Expiry:       m.Expiry.Unix(),
		Size:         m.Size,
		Version:      m.Version,
		ETag:         m.ETag,
	}
}

func (mj MetadataJSON) metadata() backends.Metadata {
	return backends.Metadata{
		DeleteKey:    mj.DeleteKey,
		AccessKey:    mj.AccessKey,
		Mimetype:     mj.Mimetype,
		ArchiveFiles: mj.ArchiveFiles,
		Sha256sum:    mj.Sha256sum,
		Expiry:       time.Unix(mj.Expiry, 0),
		Size:         mj.Size,
		Version:      mj.Version,
		ETag:         mj.ETag,
	}
}

// Delete removes the stored file and its metadata. One of them already being
// gone is not an error: the goal is that neither remains. It is done under the
// per-key lock so it cannot interleave with a publication or another delete of
// the same name.
func (b LocalfsBackend) Delete(key string) error {
	release, err := b.LockKey(key)
	if err != nil {
		return err
	}
	defer release()

	return b.DeleteLocked(key)
}

// DeleteLocked is Delete for a caller that already holds LockKey. It also
// removes a pending publication journal: whatever that journal described must
// not be recovered after the caller has deleted the key.
func (b LocalfsBackend) DeleteLocked(key string) error {
	errJournal := os.Remove(b.journalPath(key))
	if errors.Is(errJournal, fs.ErrNotExist) {
		errJournal = nil
	}

	errFile := os.Remove(path.Join(b.filesPath, key))
	errMeta := os.Remove(path.Join(b.metaPath, key))
	if errors.Is(errFile, fs.ErrNotExist) {
		errFile = nil
	}
	if errors.Is(errMeta, fs.ErrNotExist) {
		errMeta = nil
	}
	return errors.Join(errJournal, errFile, errMeta)
}

// Exists reports whether a file is stored under key. A file that is simply
// not there is (false, nil); only a storage fault is an error. It takes the
// per-key lock so a publication in another process cannot be observed half
// done.
func (b LocalfsBackend) Exists(key string) (exists bool, err error) {
	release, err := b.LockKey(key)
	if err != nil {
		return false, err
	}
	defer release()

	_, err = os.Stat(path.Join(b.filesPath, key))
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

func (b LocalfsBackend) Head(key string) (metadata backends.Metadata, err error) {
	release, err := b.LockKey(key)
	if err != nil {
		return metadata, err
	}
	defer release()

	return b.HeadLocked(key)
}

// HeadLocked is Head for a caller that already holds LockKey. A pending
// publication is recovered first, so the returned record always describes the
// bytes that a version-bound read would open.
func (b LocalfsBackend) HeadLocked(key string) (backends.Metadata, error) {
	if err := b.recoverPendingLocked(key); err != nil {
		return backends.Metadata{}, err
	}
	return readMetadata(path.Join(b.metaPath, key))
}

func readMetadata(metaPath string) (metadata backends.Metadata, err error) {
	f, err := os.Open(metaPath)
	if os.IsNotExist(err) {
		return metadata, backends.NotFoundErr
	} else if err != nil {
		return metadata, backends.BadMetadata
	}
	defer f.Close()

	decoder := json.NewDecoder(f)

	mjson := MetadataJSON{}
	if err := decoder.Decode(&mjson); err != nil {
		if errors.Is(err, io.EOF) {
			// An empty record is none. It is one being written at this moment
			// (a new record is made under its own name), or one whose write
			// was cut off: nothing can be answered from it, and the cleanup
			// takes the file for an orphan.
			return metadata, backends.NotFoundErr
		}
		return metadata, backends.BadMetadata
	}

	return mjson.metadata(), nil
}

func (b LocalfsBackend) Get(key string) (backends.Metadata, io.ReadCloser, error) {
	metadata, f, _, err := b.openFile(key, nil)
	if err != nil {
		return metadata, nil, err
	}
	return metadata, f, nil
}

// OpenFile reads the current record and opens its bytes under one lock. The
// caller owns the descriptor and can authorize and serve it after the lock is
// released, with no second metadata read.
func (b LocalfsBackend) OpenFile(key string) (backends.Metadata, *os.File, time.Time, error) {
	metadata, f, info, err := b.openFile(key, backends.NotFoundErr)
	if err != nil {
		return metadata, nil, time.Time{}, err
	}
	return metadata, f, info.ModTime(), nil
}

func (b LocalfsBackend) openFile(key string, missing error) (metadata backends.Metadata, f *os.File, info os.FileInfo, err error) {
	release, err := b.LockKey(key)
	if err != nil {
		return metadata, nil, nil, err
	}
	defer release()

	metadata, err = b.HeadLocked(key)
	if err != nil {
		return metadata, nil, nil, err
	}
	f, info, err = b.openContentLocked(key, metadata, backends.BadMetadata, missing)
	return metadata, f, info, err
}

// openContentLocked opens the stored bytes and checks that they still have the
// size the record describes. The caller must hold the per-key lock. missing
// selects the error for an absent file: nil keeps the underlying path error,
// which is what legacy Get reported when a record outlived its bytes.
func (b LocalfsBackend) openContentLocked(key string, metadata backends.Metadata, mismatch, missing error) (*os.File, os.FileInfo, error) {
	f, err := os.Open(path.Join(b.filesPath, key))
	if err != nil {
		if missing != nil && errors.Is(err, fs.ErrNotExist) {
			err = missing
		}
		return nil, nil, err
	}

	info, err := f.Stat()
	if err == nil {
		switch {
		case info.IsDir():
			err = backends.NotFoundErr
		case info.Size() != metadata.Size:
			err = mismatch
		}
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

// showVersion reports whether the record read under the lock is still the one
// the caller authorized. Version is the primary generation token, but every
// field that affects what is served or who may read it is compared too: a
// metadata-only update (a changed access key, expiry or delete key) must not
// be mistaken for the record the caller checked. Legacy records without a
// Version compare the same way, so old stores keep working.
func showVersion(current, expected backends.Metadata) bool {
	return current.Version == expected.Version &&
		current.Sha256sum == expected.Sha256sum &&
		current.Size == expected.Size &&
		current.Mimetype == expected.Mimetype &&
		current.DeleteKey == expected.DeleteKey &&
		current.AccessKey == expected.AccessKey &&
		current.ETag == expected.ETag &&
		current.Expiry.Unix() == expected.Expiry.Unix() &&
		slices.Equal(current.ArchiveFiles, expected.ArchiveFiles)
}

// openVersionLocked re-reads the record, compares it with expected and opens
// the matching bytes while the caller still holds the per-key lock.
func (b LocalfsBackend) openVersionLocked(key string, expected backends.Metadata) (*os.File, os.FileInfo, error) {
	current, err := b.HeadLocked(key)
	if err != nil {
		return nil, nil, err
	}
	if !showVersion(current, expected) {
		return nil, nil, backends.ErrVersionChanged
	}

	return b.openContentLocked(key, current, backends.ErrVersionChanged, nil)
}

// GetVersion opens the bytes the caller authorized. The comparison and the
// open happen under the per-key lock, so the descriptor cannot name a
// different generation than the record checked. The lock is released before
// the caller reads, and the open descriptor keeps those bytes alive even if a
// replacement unlinks them.
func (b LocalfsBackend) GetVersion(ctx context.Context, key string, expected backends.Metadata) (io.ReadCloser, error) {
	if err := contextErr(ctx); err != nil {
		return nil, err
	}

	release, err := b.LockKey(key)
	if err != nil {
		if ctxErr := contextErr(ctx); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, err
	}
	defer release()

	if err := contextErr(ctx); err != nil {
		return nil, err
	}

	f, _, err := b.openVersionLocked(key, expected)
	if err != nil {
		return nil, err
	}
	return f, nil
}

// ServeVersion streams the exact generation the caller authorized. The file is
// opened and checked under the lock; the lock is released before
// http.ServeContent copies the body.
func (b LocalfsBackend) ServeVersion(key string, expected backends.Metadata, w http.ResponseWriter, r *http.Request) error {
	release, err := b.LockKey(key)
	if err != nil {
		return err
	}

	f, info, err := b.openVersionLocked(key, expected)
	release()
	if err != nil {
		return err
	}
	defer f.Close()

	http.ServeContent(w, r, key, info.ModTime(), f)
	return nil
}

// ServeFile streams the stored file. This is the legacy entry point: it does
// not read the record, so a caller that already checked metadata keeps the old
// behaviour. It recovers a pending publication under the per-key lock, opens
// the file there, then releases the lock before http.ServeContent copies the
// body.
func (b LocalfsBackend) ServeFile(key string, w http.ResponseWriter, r *http.Request) (err error) {
	release, err := b.LockKey(key)
	if err != nil {
		return err
	}

	if err := b.recoverPendingLocked(key); err != nil {
		release()
		return err
	}
	f, err := os.Open(path.Join(b.filesPath, key))
	if errors.Is(err, fs.ErrNotExist) {
		release()
		return backends.NotFoundErr
	} else if err != nil {
		release()
		return err
	}
	info, err := f.Stat()
	if err == nil && info.IsDir() {
		err = backends.NotFoundErr
	}
	release()
	if err != nil {
		f.Close()
		return err
	}
	defer f.Close()

	http.ServeContent(w, r, key, info.ModTime(), f)
	return nil
}

// writeMetadata stores the metadata beside the file. The record is written to
// a temporary file and renamed over the target, so a reader never decodes a
// half-written record while it changes. A failure to create that temporary
// file is reported; it never leaves a nil file to be dereferenced.
func (b LocalfsBackend) writeMetadata(key string, metadata backends.Metadata) error {
	return b.writeMetadataLocked(key, metadata)
}

// writeMetadataLocked is writeMetadata for a caller that already holds the
// per-key lock.
func (b LocalfsBackend) writeMetadataLocked(key string, metadata backends.Metadata) error {
	encoded, err := json.Marshal(metadataJSON(metadata))
	if err != nil {
		return err
	}

	return writeFileAtomic(b.metaPath, metaTempPrefix, path.Join(b.metaPath, key), 0600, encoded)
}

// writeFileAtomic writes data to a temporary file in dir, syncs it, and
// renames it over target. The rename is the only moment the target changes.
func writeFileAtomic(dir, prefix, target string, mode os.FileMode, data []byte) error {
	f, err := newTemp(dir, prefix, mode)
	if err != nil {
		return err
	}
	name := f.Name()
	renamed := false
	defer func() {
		f.Close()
		if !renamed {
			os.Remove(name)
		}
	}()

	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, target); err != nil {
		return err
	}
	renamed = true

	return syncDir(dir)
}

// Put stores r under key in one pass. It is the legacy entry point: the body
// is staged first and then committed exactly like an upload that used Stage.
func (b LocalfsBackend) Put(key string, r io.Reader, expiry time.Time, deleteKey, accessKey string) (m backends.Metadata, err error) {
	staged, err := b.Stage(context.Background(), r, accessKey != "")
	if err != nil {
		return backends.Metadata{}, err
	}
	defer staged.Close()

	return staged.Commit(context.Background(), key, expiry, deleteKey, accessKey)
}

// PutMetadata replaces the policy record for a key under the per-key lock,
// recovering a pending publication first so the new record cannot describe
// bytes other than what the recovery would have committed.
func (b LocalfsBackend) PutMetadata(key string, m backends.Metadata) (err error) {
	release, err := b.LockKey(key)
	if err != nil {
		return err
	}
	defer release()

	if err := b.recoverPendingLocked(key); err != nil {
		return err
	}
	return b.writeMetadataLocked(key, m)
}

func (b LocalfsBackend) Size(key string) (int64, error) {
	fileInfo, err := os.Stat(path.Join(b.filesPath, key))
	if err != nil {
		return 0, err
	}

	return fileInfo.Size(), nil
}

// ModTime returns when the stored file was last written, which for a file
// without metadata is how long it has been sitting there. A missing file is
// reported like a missing metadata record.
func (b LocalfsBackend) ModTime(key string) (time.Time, error) {
	release, err := b.LockKey(key)
	if err != nil {
		return time.Time{}, err
	}
	defer release()

	return b.ModTimeLocked(key)
}

// ModTimeLocked is ModTime for a caller that already holds LockKey.
func (b LocalfsBackend) ModTimeLocked(key string) (time.Time, error) {
	fileInfo, err := os.Stat(path.Join(b.filesPath, key))
	if os.IsNotExist(err) {
		return time.Time{}, backends.NotFoundErr
	} else if err != nil {
		return time.Time{}, err
	}

	return fileInfo.ModTime(), nil
}

func (b LocalfsBackend) List() ([]string, error) {
	entries, err := os.ReadDir(b.filesPath)
	if err != nil {
		return nil, err
	}

	output := make([]string, 0, len(entries))
	for _, entry := range entries {
		output = append(output, entry.Name())
	}

	return output, nil
}

func NewLocalfsBackend(metaPath string, filesPath string) LocalfsBackend {
	return LocalfsBackend{
		metaPath:  metaPath,
		filesPath: filesPath,
	}
}

// newTemp is createTemp, as a variable so a test can force the temporary-file
// failure path deterministically.
var newTemp = createTemp

// createTemp is os.CreateTemp with an explicit mode, where os.CreateTemp makes
// a private 0600 file. A public upload uses 0666 before the umask, so a reader
// on another account or a reverse proxy serving the directory itself can still
// read it. Metadata, which holds delete and access keys, uses 0600.
func createTemp(dir, prefix string, mode os.FileMode) (*os.File, error) {
	for range 10000 {
		suffix, err := randomSuffix()
		if err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path.Join(dir, prefix+suffix), os.O_RDWR|os.O_CREATE|os.O_EXCL, mode)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return f, err
	}
	return nil, errors.New("localfs: no free name for a temporary file")
}

func randomSuffix() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func contextErr(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
		return nil
	}
}

// newVersion returns a fresh generation token. It is never empty, so a
// version-bound read can always tell generations apart.
func newVersion() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// stillStored reports whether the file open as f is still the directory entry
// at name. An unlinked upload keeps a writable descriptor on Linux, so the
// writes succeed and only this check can tell that the name is gone.
func stillStored(name string, f *os.File) error {
	openInfo, err := f.Stat()
	if err != nil {
		return err
	}
	pathInfo, err := os.Stat(name)
	if err != nil {
		return fmt.Errorf("upload disappeared before it was stored: %w", err)
	}
	if !os.SameFile(openInfo, pathInfo) {
		return errors.New("upload disappeared before it was stored")
	}
	return nil
}
