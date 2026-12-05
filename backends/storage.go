package backends

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"
)

type StorageBackend interface {
	Delete(key string) error
	Exists(key string) (bool, error)
	Head(key string) (Metadata, error)
	Get(key string) (Metadata, io.ReadCloser, error)
	Put(key string, r io.Reader, expiry time.Time, deleteKey, accessKey string) (Metadata, error)
	PutMetadata(key string, m Metadata) error
	ServeFile(key string, w http.ResponseWriter, r *http.Request) error
	Size(key string) (int64, error)
}

type MetaStorageBackend interface {
	StorageBackend
	List() ([]string, error)
}

// StagingBackend prepares an upload before its final name is locked.
type StagingBackend interface {
	Stage(ctx context.Context, r io.Reader, protected bool) (StagedUpload, error)
}

// StagedUpload owns the prepared bytes until Close, even if Commit fails.
type StagedUpload interface {
	Commit(ctx context.Context, key string, expiry time.Time, deleteKey, accessKey string) (Metadata, error)
	Close() error
}

// VersionedBackend reads the same object that the caller authorized. It returns
// ErrVersionChanged if the authorized version is no longer available.
type VersionedBackend interface {
	GetVersion(ctx context.Context, key string, expected Metadata) (io.ReadCloser, error)
	ServeVersion(key string, expected Metadata, w http.ResponseWriter, r *http.Request) error
}

var NotFoundErr = errors.New("File not found.")
var FileEmptyError = errors.New("Empty file")
var ErrVersionChanged = errors.New("stored file changed")
