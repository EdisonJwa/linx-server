package helpers

import (
	"encoding/hex"
	"hash"
	"io"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/gabriel-vasile/mimetype"
	"github.com/minio/sha256-simd"
)

// HeaderSize is how much of a file's start is kept to detect its type: the
// window every detection reads first.
const HeaderSize = 512

// MetadataWriter counts and hashes everything written through it and keeps the
// start of the content, so a file's size, checksum and type are known once its
// last byte has been stored. Writing an upload through it takes one pass over
// the data, where hashing the stored file afterwards would take a second.
type MetadataWriter struct {
	w    io.Writer
	hash hash.Hash
	size int64
	head []byte
}

// NewMetadataWriter wraps w.
func NewMetadataWriter(w io.Writer) *MetadataWriter {
	return &MetadataWriter{w: w, hash: sha256.New()}
}

func (mw *MetadataWriter) Write(p []byte) (int, error) {
	n, err := mw.w.Write(p)
	if n > 0 {
		mw.hash.Write(p[:n])
		if len(mw.head) < HeaderSize {
			take := min(HeaderSize-len(mw.head), n)
			mw.head = append(mw.head, p[:take]...)
		}
		mw.size += int64(n)
	}
	return n, err
}

// Metadata describes what has been written so far. The type is read from the
// start of the content; nothing written means no type.
func (mw *MetadataWriter) Metadata() backends.Metadata {
	m := backends.Metadata{Size: mw.size, Sha256sum: hex.EncodeToString(mw.hash.Sum(nil))}
	if len(mw.head) > 0 {
		m.Mimetype = mimetype.Detect(mw.head).String()
	}
	return m
}
