package helpers

import (
	"archive/tar"
	"archive/zip"
	"compress/bzip2"
	"compress/gzip"
	"encoding/binary"
	"errors"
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
	// maxZipDirectoryBytes bounds the central directory a listing may parse.
	// The size an archive declares for that directory is attacker controlled,
	// and archive/zip keeps reading records past it until it meets a bad
	// signature, so the declared region is checked for consistency before
	// parsing and every byte archive/zip may read is metered against this same
	// cap as well.
	maxZipDirectoryBytes = 1 << 20

	// Sizes and signatures from the zip format. Only fixed-size reads are made
	// from them.
	zipEOCDLen            = 22
	zipDirectoryHeaderLen = 46
	zipEOCDSig            = 0x06054b50
	zipDirectoryHeaderSig = 0x02014b50
	zip64Sentinel16       = 0xffff
	zip64Sentinel32       = 0xffffffff

	// zipEOCDSearchBytes is the tail archive/zip searches for the end record:
	// the last 65 KiB, since a comment can be at most 64 KiB plus the record.
	zipEOCDSearchBytes = 65 * 1024

	// zipMetadataReadOverhead is the room archive/zip is given beyond the
	// validated directory: its two end-record search windows (at most 1 KiB
	// then 65 KiB) plus the read-ahead of its record walk, which stays inside
	// the 4 KiB buffer it reads the directory through.
	zipMetadataReadOverhead = 2*zipEOCDSearchBytes + 4*1024
)

// errZipMetadataBudget reports a metadata read that would leave the budget.
var errZipMetadataBudget = errors.New("helpers: zip metadata read budget exhausted")

// zipMetadataReader caps the total bytes zip directory parsing may read, so
// record metadata that disagrees with the validated directory cannot turn into
// an unbounded read.
type zipMetadataReader struct {
	r      io.ReaderAt
	budget int64
}

func (z *zipMetadataReader) ReadAt(p []byte, off int64) (int, error) {
	if int64(len(p)) > z.budget {
		return 0, errZipMetadataBudget
	}
	n, err := z.r.ReadAt(p, off)
	z.budget -= int64(n)
	return n, err
}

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
		if budget, ok := zipMetadataBudget(r, size); ok {
			zf, zipErr := zip.NewReader(&zipMetadataReader{r: r, budget: budget}, size)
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

// zipMetadataBudget reports whether the central directory is consistent enough
// that archive/zip cannot read unbounded metadata from it, and how many bytes
// archive/zip may read while doing so.
//
// The directory size an archive declares is attacker controlled, and
// archive/zip does not stop at it: readDirectoryHeader-based init walks records
// until one has a bad signature and only then compares the number found with
// the declared count. A one-megabyte directory size therefore does not bound
// the parse by itself, and neither does the declared offset: readDirectoryEnd
// drops to offset 0 when it finds a valid header at the declared offset.
//
// This check therefore resolves the offset archive/zip will actually start at,
// refuses layouts that make that offset diverge from the validated region, and
// requires the region to be exactly a sequence of well-formed headers ending at
// the end record. The search then cannot run past that point, because the end
// record's signature is not a directory header signature. A zip64 archive is
// refused outright, since its real sizes are not in the record read here. The
// upload itself is unaffected; it is stored without a listing.
func zipMetadataBudget(r io.ReaderAt, size int64) (int64, bool) {
	if r == nil || size < zipEOCDLen {
		return 0, false
	}

	eocdOff, dirSize, dirOff, ok := readZipEOCD(r, size)
	if !ok {
		return 0, false
	}
	if dirSize > maxZipDirectoryBytes {
		return 0, false
	}

	// archive/zip derives baseOffset = endOffset - dirSize - dirOffset and walks
	// from baseOffset+dirOffset, which is endOffset-dirSize whatever baseOffset
	// turns out to be. That changes only when baseOffset is positive and a valid
	// directory header sits at dirOffset: the reader then assumes baseOffset is
	// 0 and walks from dirOffset to the end of the file instead. Refuse that
	// layout, so the region validated below is the only one the reader can walk.
	dirStart := eocdOff - int64(dirSize)
	if dirStart < 0 || dirStart >= size {
		return 0, false
	}
	if baseOffset := dirStart - int64(dirOff); baseOffset > 0 {
		var probe [zipDirectoryHeaderLen]byte
		if n, err := r.ReadAt(probe[:], int64(dirOff)); err == nil && n == len(probe) &&
			binary.LittleEndian.Uint32(probe[:4]) == zipDirectoryHeaderSig {
			return 0, false
		}
	}

	if !zipDirectoryTiles(r, dirStart, dirSize) {
		return 0, false
	}

	// Bound everything the parse may read: the two end-record search windows,
	// the validated directory, the read-ahead of the record walk, and the
	// record that stops it.
	return int64(dirSize) + zipMetadataReadOverhead, true
}

// readZipEOCD finds the end-of-central-directory record the same way
// archive/zip does - a 1 KiB window at the end of the file, then a 65 KiB one -
// so both agree on which record governs the archive. Only those fixed-size
// windows are read. Returns the record's offset and the directory size and
// offset it declares. A zip64 archive is refused because its true directory
// values live in a record this check does not follow.
func readZipEOCD(r io.ReaderAt, size int64) (eocdOff int64, dirSize uint64, dirOff uint64, ok bool) {
	for i, window := range []int64{1024, zipEOCDSearchBytes} {
		if window > size {
			window = size
		}
		buf := make([]byte, window)
		if n, err := r.ReadAt(buf, size-window); n != len(buf) || (err != nil && err != io.EOF) {
			return 0, 0, 0, false
		}

		p := findZipEOCDInBlock(buf)
		if p < 0 {
			// archive/zip only widens the search once.
			if i == 1 || window == size {
				return 0, 0, 0, false
			}
			continue
		}

		rec := buf[p:]
		entries := binary.LittleEndian.Uint16(rec[10:12])
		dirSize = uint64(binary.LittleEndian.Uint32(rec[12:16]))
		dirOff = uint64(binary.LittleEndian.Uint32(rec[16:20]))
		if entries == zip64Sentinel16 || dirSize == zip64Sentinel32 || dirOff == zip64Sentinel32 {
			return 0, 0, 0, false
		}
		return size - window + int64(p), dirSize, dirOff, true
	}
	return 0, 0, 0, false
}

// findZipEOCDInBlock scans b backwards for an end record whose comment fits in
// b, mirroring archive/zip's own search. It returns the offset in b or -1.
func findZipEOCDInBlock(b []byte) int {
	for i := len(b) - zipEOCDLen; i >= 0; i-- {
		if binary.LittleEndian.Uint32(b[i:i+4]) != zipEOCDSig {
			continue
		}
		commentLen := int(binary.LittleEndian.Uint16(b[i+20 : i+22]))
		if i+zipEOCDLen+commentLen > len(b) {
			// archive/zip gives up on a truncated comment instead of falling
			// back to an earlier record.
			return -1
		}
		return i
	}
	return -1
}

// zipDirectoryTiles reports whether the declared directory region is exactly a
// sequence of well-formed directory headers. The region is at most
// maxZipDirectoryBytes, so it is read in one bounded allocation. Rejecting
// anything that does not tile exactly keeps archive/zip from reading records
// this check did not account for.
func zipDirectoryTiles(r io.ReaderAt, start int64, size uint64) bool {
	if size > maxZipDirectoryBytes || start < 0 {
		return false
	}
	if size == 0 {
		return true
	}

	buf := make([]byte, size)
	if n, err := r.ReadAt(buf, start); n != len(buf) || (err != nil && err != io.EOF) {
		return false
	}

	for off := 0; off < len(buf); {
		if len(buf)-off < zipDirectoryHeaderLen {
			return false
		}
		if binary.LittleEndian.Uint32(buf[off:off+4]) != zipDirectoryHeaderSig {
			return false
		}
		recordLen := zipDirectoryHeaderLen +
			int(binary.LittleEndian.Uint16(buf[off+28:off+30])) + // file name
			int(binary.LittleEndian.Uint16(buf[off+30:off+32])) + // extra field
			int(binary.LittleEndian.Uint16(buf[off+32:off+34])) // comment
		if recordLen > len(buf)-off {
			return false
		}
		off += recordLen
	}
	return true
}
