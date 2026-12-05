package localfs

import (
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
	"time"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/andreimarcu/linx-server/helpers"
)

// Prefixes of the temporary files an upload and a metadata record are
// written to first when they replace what is already stored under a name.
const (
	uploadTempPrefix = ".linx-upload-"
	metaTempPrefix   = ".linx-meta-"
)

type LocalfsBackend struct {
	metaPath  string
	filesPath string
}

type MetadataJSON struct {
	DeleteKey    string   `json:"delete_key"`
	AccessKey    string   `json:"access_key,omitempty"`
	Sha256sum    string   `json:"sha256sum"`
	Mimetype     string   `json:"mimetype"`
	Size         int64    `json:"size"`
	Expiry       int64    `json:"expiry"`
	ArchiveFiles []string `json:"archive_files,omitempty"`
}

// Delete removes the stored file and its metadata. One of them already being
// gone is not an error: the goal is that neither remains.
func (b LocalfsBackend) Delete(key string) error {
	errFile := os.Remove(path.Join(b.filesPath, key))
	errMeta := os.Remove(path.Join(b.metaPath, key))
	if errors.Is(errFile, fs.ErrNotExist) {
		errFile = nil
	}
	if errors.Is(errMeta, fs.ErrNotExist) {
		errMeta = nil
	}
	return errors.Join(errFile, errMeta)
}

// Exists reports whether a file is stored under key. A file that is simply
// not there is (false, nil); only a storage fault is an error.
func (b LocalfsBackend) Exists(key string) (bool, error) {
	_, err := os.Stat(path.Join(b.filesPath, key))
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

func (b LocalfsBackend) Head(key string) (metadata backends.Metadata, err error) {
	f, err := os.Open(path.Join(b.metaPath, key))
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

	metadata.DeleteKey = mjson.DeleteKey
	metadata.AccessKey = mjson.AccessKey
	metadata.Mimetype = mjson.Mimetype
	metadata.ArchiveFiles = mjson.ArchiveFiles
	metadata.Sha256sum = mjson.Sha256sum
	metadata.Expiry = time.Unix(mjson.Expiry, 0)
	metadata.Size = mjson.Size

	return
}

func (b LocalfsBackend) Get(key string) (metadata backends.Metadata, f io.ReadCloser, err error) {
	metadata, err = b.Head(key)
	if err != nil {
		return
	}

	f, err = os.Open(path.Join(b.filesPath, key))
	if err != nil {
		return
	}

	return
}

// ServeFile streams the stored file. It opens the file once and serves it
// through http.ServeContent, which handles ranges and If-Modified-Since from
// the file itself: the caller has already read the metadata, so a download
// costs one open and one stat and no second metadata read.
func (b LocalfsBackend) ServeFile(key string, w http.ResponseWriter, r *http.Request) (err error) {
	f, err := os.Open(path.Join(b.filesPath, key))
	if errors.Is(err, fs.ErrNotExist) {
		return backends.NotFoundErr
	} else if err != nil {
		return err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return err
	}
	// A directory under a file's name is not a file to serve (and must not
	// become a listing).
	if info.IsDir() {
		return backends.NotFoundErr
	}

	http.ServeContent(w, r, key, info.ModTime(), f)
	return nil
}

// writeMetadata stores the metadata beside the file. A record that is
// already there is replaced whole: the new one is written to a temporary file
// and renamed over the old, so a reader never decodes a half-written record
// while it changes. A new record has no reader to catch mid-write (nothing is
// answerable under a name before its record exists), so it is made under its
// own name at once: a rename costs as much as writing a small file on some
// systems, and an upload makes two files.
func (b LocalfsBackend) writeMetadata(key string, metadata backends.Metadata) error {
	metaPath := path.Join(b.metaPath, key)

	mjson := MetadataJSON{
		DeleteKey:    metadata.DeleteKey,
		AccessKey:    metadata.AccessKey,
		Mimetype:     metadata.Mimetype,
		ArchiveFiles: metadata.ArchiveFiles,
		Sha256sum:    metadata.Sha256sum,
		Expiry:       metadata.Expiry.Unix(),
		Size:         metadata.Size,
	}

	encoded, err := json.Marshal(mjson)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(metaPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, fs.ErrExist) {
		f, err = createTemp(b.metaPath, metaTempPrefix, 0600)
	} else if err != nil {
		return err
	}
	name := f.Name()

	_, err = f.Write(encoded)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil && name != metaPath {
		err = os.Rename(name, metaPath)
	}
	if err != nil {
		os.Remove(name)
	}
	return err
}

// Put stores r under key in one pass. The content is counted and hashed as it
// is written, and the file is not read a second time for its checksum.
//
// The bytes always land in a temporary file first. Nothing is answerable under
// key until that file is complete: a new name gets its metadata and then the
// rename, and a name that is already stored keeps serving the old bytes until
// the new metadata is in place and the rename follows it. An upload that fails
// before that rename leaves the stored file as it was. Publishing the metadata
// before the bytes means a password-protected replacement is never served, even
// briefly, under the old record.
//
// A password-protected file is mode 0600. A public file stays mode 0666 before
// the umask, so another account or a reverse proxy can still read the directory.
func (b LocalfsBackend) Put(key string, r io.Reader, expiry time.Time, deleteKey, accessKey string) (m backends.Metadata, err error) {
	filePath := path.Join(b.filesPath, key)

	f, err := createTemp(b.filesPath, uploadTempPrefix, 0666)
	if err != nil {
		return m, err
	}
	name := f.Name()
	defer func() {
		// Close before remove: Windows refuses to remove an open file.
		f.Close()
		// A successful publish renamed this path away. Removing what is left
		// only takes the temporary file of an upload that did not finish.
		os.Remove(name)
	}()

	mw := helpers.NewMetadataWriter(f)
	if _, err = helpers.CopyBuffered(mw, r); err != nil {
		return m, err
	}
	m = mw.Metadata()
	if m.Size == 0 {
		return m, backends.FileEmptyError
	}

	m.Expiry = expiry
	m.DeleteKey = deleteKey
	m.AccessKey = accessKey
	// Only an archive is read back to list what it holds.
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return m, err
	}
	m.ArchiveFiles, _ = helpers.ListArchiveFiles(m.Mimetype, m.Size, f)

	if accessKey != "" {
		if err = f.Chmod(0600); err != nil {
			return m, err
		}
	}
	// Cleanup may have unlinked a temporary file that sat idle past its grace
	// period. Writing metadata for it would publish a name whose bytes are gone.
	if err = stillStored(name, f); err != nil {
		return m, err
	}
	if err = f.Close(); err != nil {
		return m, err
	}

	if _, statErr := os.Lstat(filePath); errors.Is(statErr, fs.ErrNotExist) {
		err = b.publishNew(key, name, filePath, m)
	} else if statErr != nil {
		err = statErr
	} else {
		err = b.replaceStored(key, name, filePath, m)
	}
	return m, err
}

// publishNew writes the metadata and then moves the finished temporary file
// onto key. If the rename fails, the metadata is removed again: a record must
// not outlive an upload that the caller is about to hear failed.
func (b LocalfsBackend) publishNew(key, tempName, filePath string, m backends.Metadata) error {
	if err := b.writeMetadata(key, m); err != nil {
		return err
	}
	if err := os.Rename(tempName, filePath); err != nil {
		os.Remove(path.Join(b.metaPath, key))
		return err
	}
	return nil
}

// replaceStored publishes new metadata while the old bytes are still the ones
// served, then renames the new bytes over them. The previous record is put
// back if that rename fails, so a metadata failure cannot destroy the file
// that was already stored.
func (b LocalfsBackend) replaceStored(key, tempName, filePath string, m backends.Metadata) error {
	metaPath := path.Join(b.metaPath, key)
	oldMeta, readErr := os.ReadFile(metaPath)
	if readErr != nil && !errors.Is(readErr, fs.ErrNotExist) {
		return readErr
	}

	if err := b.writeMetadata(key, m); err != nil {
		return err
	}
	if err := os.Rename(tempName, filePath); err != nil {
		if readErr == nil {
			_ = os.WriteFile(metaPath, oldMeta, 0600)
		} else {
			os.Remove(metaPath)
		}
		return err
	}
	return nil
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

func (b LocalfsBackend) PutMetadata(key string, m backends.Metadata) (err error) {
	err = b.writeMetadata(key, m)
	if err != nil {
		return
	}

	return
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
