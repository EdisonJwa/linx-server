package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func cleanStore(t *testing.T) (filesDir, metaDir string) {
	t.Helper()
	root := t.TempDir()
	filesDir = filepath.Join(root, "files")
	metaDir = filepath.Join(root, "meta")
	if err := os.Mkdir(filesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(metaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return filesDir, metaDir
}

// TestRunExitsZeroOnCleanStore checks a normal pass succeeds.
func TestRunExitsZeroOnCleanStore(t *testing.T) {
	filesDir, metaDir := cleanStore(t)

	var stderr bytes.Buffer
	if code := run([]string{"-filespath", filesDir, "-metapath", metaDir, "-nologs"}, &stderr); code != 0 {
		t.Fatalf("run exited %d on a clean store, expected 0 (stderr %q)", code, stderr.String())
	}
}

// TestRunExitsNonZeroOnCleanupError is the lead-13 CLI half: the tool must
// print the error and exit non-zero instead of panicking.
func TestRunExitsNonZeroOnCleanupError(t *testing.T) {
	_, metaDir := cleanStore(t)
	filesPath := filepath.Join(t.TempDir(), "files-is-a-file")
	if err := os.WriteFile(filesPath, []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	code := run([]string{"-filespath", filesPath, "-metapath", metaDir, "-nologs"}, &stderr)
	if code != 1 {
		t.Fatalf("run exited %d on an unlistable store, expected 1 (stderr %q)", code, stderr.String())
	}
	if stderr.Len() == 0 {
		t.Fatal("run printed no error message, expected the cleanup failure to be reported")
	}
}
