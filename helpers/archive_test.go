package helpers

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

// tarWithEntries builds an uncompressed tar with n regular entries, using
// nameFn to name entry i.
func tarWithEntries(t *testing.T, n int, nameFn func(i int) string) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for i := 0; i < n; i++ {
		name := nameFn(i)
		body := []byte("x")
		hdr := &tar.Header{
			Name:     name,
			Mode:     0o644,
			Size:     int64(len(body)),
			Typeflag: tar.TypeReg,
			ModTime:  time.Unix(0, 0),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("writing header %d (%d bytes name): %v", i, len(name), err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func listBytes(t *testing.T, mimetype string, data []byte) []string {
	t.Helper()
	files, err := ListArchiveFiles(mimetype, int64(len(data)), bytes.NewReader(data))
	if err != nil {
		t.Fatalf("ListArchiveFiles returned error: %v", err)
	}
	return files
}

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func zipBytes(t *testing.T, names []string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range names {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestListArchiveFilesCapsEntries is the lead-16 regression test: a tar with
// 5000 entries must produce exactly 1000 listed names.
func TestListArchiveFilesCapsEntries(t *testing.T) {
	data := tarWithEntries(t, 5000, func(i int) string { return fmt.Sprintf("entry-%05d.txt", i) })

	files := listBytes(t, "application/x-tar", data)
	if len(files) != maxArchiveEntries {
		t.Fatalf("listed %d entries, expected the cap of %d", len(files), maxArchiveEntries)
	}
	if files[0] != "entry-00000.txt" {
		t.Fatalf("first listed entry was %q, expected %q", files[0], "entry-00000.txt")
	}
}

// TestListArchiveFilesCapsNameBytes checks the total-name-byte cap stops the
// listing even when the entry count is far below the entry cap.
func TestListArchiveFilesCapsNameBytes(t *testing.T) {
	// 300 entries of 1024-byte names: the 256th name crosses the 256 KiB cap.
	longName := func(i int) string {
		return fmt.Sprintf("%03d-", i) + strings.Repeat("n", 1020)
	}
	data := tarWithEntries(t, 300, longName)

	files := listBytes(t, "application/x-tar", data)
	if len(files) == 0 {
		t.Fatal("listing returned no entries, expected the cap to truncate instead of fail")
	}
	if len(files) >= 300 {
		t.Fatalf("listed %d entries, expected the byte cap to stop the listing early", len(files))
	}

	total := 0
	for _, name := range files {
		total += len(name)
	}
	if total > maxArchiveNameBytes {
		t.Fatalf("kept %d name bytes, expected at most %d", total, maxArchiveNameBytes)
	}
	// The cap must be close: a listing that stopped for any other reason
	// (e.g. a read error) would leave far more room.
	if total < maxArchiveNameBytes-len(longName(299)) {
		t.Fatalf("kept only %d name bytes, expected the cap of %d to be reached", total, maxArchiveNameBytes)
	}
}

// TestListArchiveFilesGzipTar checks the gzip branch is reachable with the
// MIME string the mimetype library actually reports for gzip content.
func TestListArchiveFilesGzipTar(t *testing.T) {
	inner := tarWithEntries(t, 3, func(i int) string { return fmt.Sprintf("inner-%d.txt", i) })
	outer := gzipBytes(t, inner)

	for _, mimetype := range []string{"application/gzip", "application/x-gzip"} {
		t.Run(mimetype, func(t *testing.T) {
			files := listBytes(t, mimetype, outer)
			expected := []string{"inner-0.txt", "inner-1.txt", "inner-2.txt"}
			if strings.Join(files, ",") != strings.Join(expected, ",") {
				t.Fatalf("listed %v, expected %v", files, expected)
			}
		})
	}
}

// TestListArchiveFilesDetectedMimetype feeds real gzip content through
// GenerateMetadata and then the listing, so the selector is checked against
// the string the pinned mimetype library really returns.
func TestListArchiveFilesDetectedMimetype(t *testing.T) {
	inner := tarWithEntries(t, 2, func(i int) string { return fmt.Sprintf("detected-%d.txt", i) })
	outer := gzipBytes(t, inner)

	m, err := GenerateMetadata(bytes.NewReader(outer))
	if err != nil {
		t.Fatalf("GenerateMetadata returned error: %v", err)
	}
	if m.Mimetype != "application/gzip" {
		t.Fatalf("detected mimetype was %q, expected %q", m.Mimetype, "application/gzip")
	}

	files := listBytes(t, m.Mimetype, outer)
	if len(files) != 2 {
		t.Fatalf("listed %v for detected gzip content, expected 2 tar entries", files)
	}
}

// TestListArchiveFilesZip checks the zip branch.
func TestListArchiveFilesZip(t *testing.T) {
	names := []string{"a.txt", "dir/b.txt", "dir/c.txt"}
	data := zipBytes(t, names)

	files := listBytes(t, "application/zip", data)
	if strings.Join(files, ",") != "a.txt,dir/b.txt,dir/c.txt" {
		t.Fatalf("listed %v, expected %v", files, names)
	}
}

// zipEOCDOffset returns the offset of the end-of-central-directory record, so
// a test can adjust the directory metadata it declares without rebuilding the
// whole archive.
func zipEOCDOffset(t *testing.T, data []byte) int {
	t.Helper()
	for i := len(data) - 22; i >= 0; i-- {
		if binary.LittleEndian.Uint32(data[i:i+4]) == 0x06054b50 {
			return i
		}
	}
	t.Fatal("no end-of-central-directory record in the fixture")
	return 0
}

// TestListArchiveFilesZipInconsistentDirectory checks the regression this fix
// is about: the directory size and offset an archive declares are not what
// archive/zip bounds its record walk with, so a declaration that disagrees with
// the records must stop the listing rather than let the reader walk on. The
// upload still succeeds; only the listing is skipped.
func TestListArchiveFilesZipInconsistentDirectory(t *testing.T) {
	base := zipBytes(t, []string{"a.txt", "dir/b.txt"})
	eocd := zipEOCDOffset(t, base)
	declared := int64(binary.LittleEndian.Uint32(base[eocd+12 : eocd+16]))

	// Each case keeps the records intact and disagrees with their real extent:
	// shorter by one byte, shorter by a header, and longer by one byte.
	for _, delta := range []int64{-1, -46, 1} {
		data := append([]byte(nil), base...)
		size := declared + delta
		if size < 0 {
			continue
		}
		binary.LittleEndian.PutUint32(data[eocd+12:eocd+16], uint32(size))

		files, err := ListArchiveFiles("application/zip", int64(len(data)), bytes.NewReader(data))
		if err != nil {
			t.Fatalf("delta %d: ListArchiveFiles returned error: %v", delta, err)
		}
		if len(files) != 0 {
			t.Fatalf("delta %d: listed %v, expected no listing when the declared directory disagrees with its records", delta, files)
		}
	}
}

// TestListArchiveFilesZip64Excluded pins that a zip64 archive is not listed:
// its real directory sizes are not in the end record this check reads, so they
// cannot be bounded.
func TestListArchiveFilesZip64Excluded(t *testing.T) {
	data := zipBytes(t, []string{"a.txt"})
	eocd := zipEOCDOffset(t, data)
	// Mark the end record as zip64 by maxing the size and offset fields.
	binary.LittleEndian.PutUint32(data[eocd+12:eocd+16], 0xffffffff)
	binary.LittleEndian.PutUint32(data[eocd+16:eocd+20], 0xffffffff)

	files, err := ListArchiveFiles("application/zip", int64(len(data)), bytes.NewReader(data))
	if err != nil {
		t.Fatalf("ListArchiveFiles returned error: %v", err)
	}
	if len(files) != 0 {
		t.Fatalf("listed %v from a zip64-marked archive, expected no listing", files)
	}
}

// countingReaderAt records how many bytes were read through it.
type countingReaderAt struct {
	r io.ReaderAt
	n int64
}

func (c *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	c.n += int64(n)
	return n, err
}

// TestZipMetadataReaderEnforcesBudget is the reader-level regression: once the
// metadata budget is spent, further reads fail without touching the file, so a
// directory declaration cannot make the parser read past the budget.
func TestZipMetadataReaderEnforcesBudget(t *testing.T) {
	data := zipBytes(t, []string{"a.txt", "dir/b.txt"})
	underlying := &countingReaderAt{r: bytes.NewReader(data)}
	metered := &zipMetadataReader{r: underlying, budget: 8}

	if _, err := zip.NewReader(metered, int64(len(data))); !errors.Is(err, errZipMetadataBudget) {
		t.Fatalf("zip.NewReader with a spent budget returned %v, expected %v", err, errZipMetadataBudget)
	}
	if underlying.n != 0 {
		t.Fatalf("read %d bytes through a spent budget, expected the file to be untouched", underlying.n)
	}

	// With the budget the listing computes, the same archive parses and stays
	// inside it.
	budget, ok := zipMetadataBudget(bytes.NewReader(data), int64(len(data)))
	if !ok {
		t.Fatal("zipMetadataBudget refused a well-formed archive")
	}
	if budget <= 0 || budget > maxZipDirectoryBytes+zipMetadataReadOverhead {
		t.Fatalf("budget %d is outside (0, %d]", budget, maxZipDirectoryBytes+zipMetadataReadOverhead)
	}
	metered = &zipMetadataReader{r: underlying, budget: budget}
	if _, err := zip.NewReader(metered, int64(len(data))); err != nil {
		t.Fatalf("zip.NewReader failed inside the budget: %v", err)
	}
	if metered.budget < 0 {
		t.Fatalf("metadata parse overran its budget by %d bytes", -metered.budget)
	}
}

// TestListArchiveFilesTruncated checks partial archives return what could be
// read instead of panicking or erroring.
func TestListArchiveFilesTruncated(t *testing.T) {
	full := tarWithEntries(t, 10, func(i int) string { return fmt.Sprintf("truncated-%d.txt", i) })
	// Cut inside the first entry's data block.
	cut := full[:700]

	files := listBytes(t, "application/x-tar", cut)
	if len(files) != 1 {
		t.Fatalf("listed %v from a truncated tar, expected the one complete header", files)
	}

	// A tar cut before any complete header lists nothing and does not panic.
	if files := listBytes(t, "application/x-tar", full[:100]); len(files) != 0 {
		t.Fatalf("listed %v from a tar with no complete header, expected nothing", files)
	}

	// Truncated gzip must behave the same way.
	gz := gzipBytes(t, full)
	if files := listBytes(t, "application/gzip", gz[:len(gz)/2]); len(files) > 10 {
		t.Fatalf("listed %d entries from a truncated gzip tar", len(files))
	}
}

// TestListArchiveFilesGzipBomb checks a compressed bomb is cut off: the small
// input decompresses far past the limit, so the listing must stop quickly and
// keep only the entries that fit in the bounded stream.
func TestListArchiveFilesGzipBomb(t *testing.T) {
	var inner bytes.Buffer
	tw := tar.NewWriter(&inner)
	name := "bomb.txt"
	zeroes := make([]byte, 1<<20)
	const entries = 96 // 96 MiB decompressed, past the 64 MiB cap
	for i := 0; i < entries; i++ {
		if err := tw.WriteHeader(&tar.Header{
			Name:     name,
			Mode:     0o644,
			Size:     int64(len(zeroes)),
			Typeflag: tar.TypeReg,
			ModTime:  time.Unix(0, 0),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(zeroes); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	bomb := gzipBytes(t, inner.Bytes())
	if len(bomb) > 1<<20 {
		t.Fatalf("bomb fixture is %d compressed bytes, expected a small file", len(bomb))
	}

	start := time.Now()
	files := listBytes(t, "application/gzip", bomb)
	elapsed := time.Since(start)

	if elapsed > 10*time.Second {
		t.Fatalf("listing the gzip bomb took %v, expected the decompression limit to cut it off", elapsed)
	}
	// Each entry occupies a 512-byte header plus 1 MiB of data, so a 64 MiB
	// decompressed budget admits roughly 64 entries and definitely not all.
	maxAdmitted := maxArchiveDecompressedBytes/(1<<20) + 2
	if len(files) > maxAdmitted {
		t.Fatalf("listed %d entries, expected at most %d under the decompression limit", len(files), maxAdmitted)
	}
	if len(files) == 0 {
		t.Fatalf("listed no entries, expected the entries inside the decompression limit")
	}
}

// TestListArchiveFilesNilReturnForUnknownMimetype pins that non-archives still
// list nothing.
func TestListArchiveFilesUnknownMimetype(t *testing.T) {
	data := []byte("just some text")
	files, err := ListArchiveFiles("text/plain; charset=utf-8", int64(len(data)), bytes.NewReader(data))
	if err != nil {
		t.Fatalf("ListArchiveFiles returned error: %v", err)
	}
	if len(files) != 0 {
		t.Fatalf("listed %v for non-archive content, expected nothing", files)
	}
}

// bzip2TarFixture is a bzip2-compressed tar holding bz-0.txt and bz-1.txt,
// generated once with tar --format=ustar and bzip2 -9 so the bzip2 listing
// branch can be exercised without a compressor dependency.
const bzip2TarFixture = "QlpoOTFBWSZTWeVPq8cAAJZ7gMEAAAJAA3+AAEBwEB7QQAggAJKEqjeiJoANA0BVEptI0yZGnqaG" +
	"ONnZq6QH9NYiEMso2ZqNEsF51lEFExupdmoaSLL1Uns7qFS1jVhcqkeREgZCGEExhxgmSICHBBU4" +
	"KKJQq+N31+buGLhiiDkXckU4UJDlT6vH"

// TestListArchiveFilesBzip2Tar checks the bzip2 branch is reachable with the
// MIME string the mimetype library reports for bzip2 content.
func TestListArchiveFilesBzip2Tar(t *testing.T) {
	data, err := base64.StdEncoding.DecodeString(bzip2TarFixture)
	if err != nil {
		t.Fatal(err)
	}

	for _, mimetype := range []string{"application/x-bzip2", "application/x-bzip"} {
		t.Run(mimetype, func(t *testing.T) {
			files := listBytes(t, mimetype, data)
			if strings.Join(files, ",") != "bz-0.txt,bz-1.txt" {
				t.Fatalf("listed %v, expected the two tar entries", files)
			}
		})
	}

	if m, err := GenerateMetadata(bytes.NewReader(data)); err != nil {
		t.Fatalf("GenerateMetadata returned error: %v", err)
	} else if m.Mimetype != "application/x-bzip2" {
		t.Fatalf("detected mimetype was %q, expected %q", m.Mimetype, "application/x-bzip2")
	}
}
