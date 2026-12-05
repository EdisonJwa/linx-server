package localfs

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	f, err := os.OpenFile(metaPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0666)
	if errors.Is(err, fs.ErrExist) {
		f, err = createTemp(b.metaPath, metaTempPrefix)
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
// A new name is made under its own name: nothing is answerable under a name
// before its metadata exists, so nothing is ever served half-written, and an
// upload that fails midway is taken away again. A name that is already stored
// is replaced whole: the new content is written beside the old file and
// renamed over it once it is complete, so the old file is served until the
// last moment and an upload that fails midway leaves it as it was.
func (b LocalfsBackend) Put(key string, r io.Reader, expiry time.Time, deleteKey, accessKey string) (m backends.Metadata, err error) {
	filePath := path.Join(b.filesPath, key)

	f, err := os.OpenFile(filePath, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0666)
	if errors.Is(err, fs.ErrExist) {
		f, err = createTemp(b.filesPath, uploadTempPrefix)
	} else if err != nil {
		return m, err
	}
	// What is on disk until the upload is complete: the file under its own
	// name, or a temporary one beside the file it replaces.
	name := f.Name()
	keep := false
	defer func() {
		// What is not kept is taken away: the part of an upload that failed.
		f.Close()
		if !keep {
			os.Remove(name)
		}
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

	if err = f.Close(); err != nil {
		return m, err
	}
	if name != filePath {
		if err = os.Rename(name, filePath); err != nil {
			return m, err
		}
	}
	keep = true
	if err = b.writeMetadata(key, m); err != nil {
		os.Remove(filePath)
		return m, err
	}

	return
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

// createTemp is os.CreateTemp with the file mode os.Create gives: 0666
// before the umask, where os.CreateTemp makes a private 0600 file. A stored
// upload keeps the permissions it always had, for a reader on another account
// or a reverse proxy serving the directory itself.
func createTemp(dir, prefix string) (*os.File, error) {
	for range 10000 {
		suffix, err := randomSuffix()
		if err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path.Join(dir, prefix+suffix), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0666)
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
