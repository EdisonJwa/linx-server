package helpers

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"fmt"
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
