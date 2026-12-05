package server

import (
	"os"
	"path/filepath"
	"testing"
)

// TestResolveConfigPathUsesExecutableDirectory checks a bare relative -config
// is resolved next to the running executable, not next to os.Args[0] (which
// may be a PATH lookup or a symlink).
func TestResolveConfigPathUsesExecutableDirectory(t *testing.T) {
	executablePath, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	got, err := resolveConfigPath("linx.ini")
	if err != nil {
		t.Fatalf("resolveConfigPath: %v", err)
	}
	want := filepath.Join(filepath.Dir(executablePath), "linx.ini")
	if got != want {
		t.Fatalf("resolveConfigPath(%q) = %q, want %q", "linx.ini", got, want)
	}
	if !filepath.IsAbs(got) {
		t.Fatalf("resolveConfigPath(%q) = %q, want an absolute path", "linx.ini", got)
	}
}

func TestResolveConfigPathKeepsExplicitPaths(t *testing.T) {
	absolute := filepath.Join(t.TempDir(), "linx.ini")

	cases := []struct {
		name   string
		config string
		want   string
	}{
		{"absolute", absolute, absolute},
		{"explicitly current directory", "./linx.ini", "./linx.ini"},
		{"empty", "", ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveConfigPath(tc.config)
			if err != nil {
				t.Fatalf("resolveConfigPath(%q): %v", tc.config, err)
			}
			if got != tc.want {
				t.Fatalf("resolveConfigPath(%q) = %q, want %q", tc.config, got, tc.want)
			}
		})
	}
}
