package backends

import (
	"errors"
	"time"
)

type Metadata struct {
	DeleteKey    string
	AccessKey    string
	Sha256sum    string
	Mimetype     string
	Size         int64
	Expiry       time.Time
	ArchiveFiles []string
	// Version and ETag identify the stored object for a version-bound read.
	Version string
	ETag    string
}

var BadMetadata = errors.New("Corrupted metadata.")
