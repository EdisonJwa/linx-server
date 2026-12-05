package helpers

import (
	"io"
	"sync"

	"github.com/andreimarcu/linx-server/backends"
)

// GenerateMetadata reads r to its end and returns the size, SHA-256 checksum
// and detected type of its content.
func GenerateMetadata(r io.Reader) (backends.Metadata, error) {
	mw := NewMetadataWriter(io.Discard)
	if _, err := CopyBuffered(mw, r); err != nil {
		return backends.Metadata{}, err
	}
	return mw.Metadata(), nil
}

// CopyBuffered is io.Copy through a large buffer, so a reader that cannot
// write itself is read in mebibytes instead of the standard 32 KiB.
func CopyBuffered(dst io.Writer, src io.Reader) (int64, error) {
	bufp := copyBufferPool.Get().(*[]byte)
	defer copyBufferPool.Put(bufp)
	return io.CopyBuffer(dst, src, *bufp)
}

// copyBufferSize is that buffer. The standard library's default of 32 KiB
// costs a write and a hash step for every 32 KiB of a file.
const copyBufferSize = 1 << 20

var copyBufferPool = sync.Pool{New: func() any {
	buf := make([]byte, copyBufferSize)
	return &buf
}}
