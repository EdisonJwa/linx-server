package helpers

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"encoding/binary"
	"io"
	"sort"
)

const (
	// maxArchiveEntries bounds how many entry names a listing keeps. An
	// archive with more entries is legitimate, so the listing is truncated
	// rather than failed.
	maxArchiveEntries = 1000
	// maxArchiveNameBytes bounds the total entry-name bytes kept for one
	// listing, which in turn bounds the metadata written per upload.
	maxArchiveNameBytes = 256 * 1024
	// maxArchiveDecompressedBytes bounds how much a compressed archive may
	// expand while it is being listed.
	maxArchiveDecompressedBytes = 64 << 20
	// maxZipDirectoryBytes bounds the central directory archive/zip will
	// parse. NewReader builds a header for every entry before this listing
	// can stop at maxArchiveEntries, so a multi-gigabyte directory is refused
	// outright and the upload is stored without a file list.
	maxZipDirectoryBytes = 1 << 20
)

type ReadSeekerAt interface {
	io.Reader
	io.Seeker
	io.ReaderAt
}

// archiveLister accumulates entry names under the listing caps.
type archiveLister struct {
	files     []string
	nameBytes int
	full      bool
}

// add records name and reports whether listing may continue.
func (l *archiveLister) add(name string) bool {
	if l.full {
		return false
	}
	if len(l.files) >= maxArchiveEntries || l.nameBytes+len(name) > maxArchiveNameBytes {
		l.full = true
		return false
	}

	l.files = append(l.files, name)
	l.nameBytes += len(name)

	if len(l.files) >= maxArchiveEntries || l.nameBytes >= maxArchiveNameBytes {
		l.full = true
		return false
	}
	return true
}

// listTarEntries walks the tar headers and records dir and regular entries.
// Data blocks are only walked as archive/tar skips them; the loop stops as
// soon as a cap is reached, so no further entry (or its data) is read.
func listTarEntries(l *archiveLister, r io.Reader) {
	tReadr := tar.NewReader(r)
	for !l.full {
		hdr, err := tReadr.Next()
		if err != nil {
			return
		}
		if hdr.Typeflag == tar.TypeDir || hdr.Typeflag == tar.TypeReg {
			l.add(hdr.Name)
		}
	}
}

// ListArchiveFiles returns the names of the directories and regular files
// stored in an archive, sorted. The listing is capped at maxArchiveEntries
// entries and maxArchiveNameBytes of names; when an archive exceeds either
// cap the listing is truncated and no error is returned. Unreadable or
// truncated archives yield whatever could be listed.
func ListArchiveFiles(mimetype string, size int64, r ReadSeekerAt) (files []string, err error) {
	lister := &archiveLister{}

	// The mimetype library reports the primary types "application/gzip" and
	// "application/x-bzip2"; the x-gzip/x-bzip spellings are accepted too
	// because they are aliases of the same formats.
	switch mimetype {
	case "application/x-tar":
		listTarEntries(lister, r)
	case "application/gzip", "application/x-gzip":
		gzf, gzErr := gzip.NewReader(r)
		if gzErr == nil {
			defer gzf.Close()
			listTarEntries(lister, io.LimitReader(gzf, maxArchiveDecompressedBytes))
		}
	case "application/x-bzip2", "application/x-bzip":
		listTarEntries(lister, io.LimitReader(bzip2.NewReader(r), maxArchiveDecompressedBytes))
	case "application/zip":
		if zipDirectoryIsBounded(r, size) {
			zf, zipErr := zip.NewReader(r, size)
			if zipErr == nil {
				for _, f := range zf.File {
					if !lister.add(f.Name) {
						break
					}
				}
			}
		}
	}

	files = lister.files
	sort.Strings(files)
	return
}

// zipDirectoryIsBounded reports whether the central directory is small enough
// to parse. A zip64 archive, or any directory larger than maxZipDirectoryBytes,
// is not: archive/zip reads the whole directory into memory before a single
// name can be skipped. The upload itself is unaffected; it is stored without
// a listing.
func zipDirectoryIsBounded(r io.ReaderAt, size int64) bool {
	const (
		eocdSize        = 22
		eocdSig         = 0x06054b50
		maxComment      = 0xffff
		zip64Sentinel16 = 0xffff
		zip64Sentinel32 = 0xffffffff
	)
	if size < eocdSize || r == nil {
		return false
	}

	tailLen := int64(eocdSize + maxComment)
	if tailLen > size {
		tailLen = size
	}
	buf := make([]byte, tailLen)
	if _, err := r.ReadAt(buf, size-tailLen); err != nil && err != io.EOF {
		return false
	}

	sig := []byte{0x50, 0x4b, 0x05, 0x06}
	for i := len(buf) - eocdSize; i >= 0; i-- {
		if !bytes.Equal(buf[i:i+4], sig) {
			continue
		}
		if binary.LittleEndian.Uint32(buf[i:i+4]) != eocdSig {
			continue
		}
		entries := binary.LittleEndian.Uint16(buf[i+10 : i+12])
		dirSize := binary.LittleEndian.Uint32(buf[i+12 : i+16])
		if entries == zip64Sentinel16 || dirSize == zip64Sentinel32 {
			return false
		}
		return dirSize <= maxZipDirectoryBytes
	}
	return false
}
