package helpers

import (
	"archive/tar"
	"archive/zip"
	"compress/bzip2"
	"compress/gzip"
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
		zf, zipErr := zip.NewReader(r, size)
		if zipErr == nil {
			for _, f := range zf.File {
				if !lister.add(f.Name) {
					break
				}
			}
		}
	}

	files = lister.files
	sort.Strings(files)
	return
}
