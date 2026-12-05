package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andreimarcu/linx-server/auth/apikeys"
)

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) {
	return 0, errors.New("read failure")
}

func TestReadKeyLine(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{name: "line", input: "secret\nignored\n", want: "secret"},
		{name: "CRLF line", input: "secret\r\nignored\r\n", want: "secret"},
		{name: "no trailing newline", input: "secret", want: "secret"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := readKeyLine(strings.NewReader(tc.input))
			if err != nil {
				t.Fatalf("readKeyLine returned an error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("readKeyLine = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReadKeyLineRejectsEmptyInput(t *testing.T) {
	if got, err := readKeyLine(strings.NewReader("")); err == nil {
		t.Fatalf("readKeyLine accepted empty input and returned %q", got)
	}
}

func TestReadKeyLineReportsScannerError(t *testing.T) {
	if got, err := readKeyLine(failingReader{}); err == nil {
		t.Fatalf("readKeyLine ignored a scanner error and returned %q", got)
	}
}

func TestGenerateKeyRejectsEmptyAndWhitespaceOnly(t *testing.T) {
	for _, key := range []string{"", " ", "\t", "\r", "\n", " \t\r\n"} {
		if line, err := generateKey(key); err == nil {
			t.Fatalf("generateKey(%q) = %q, want an error", key, line)
		}
	}
}

func TestGenerateKeyProducesVerifiableSaltedLine(t *testing.T) {
	const key = "some key"

	line, err := generateKey(key)
	if err != nil {
		t.Fatalf("generateKey: %v", err)
	}

	parts := strings.Split(line, "$")
	if len(parts) != 3 || parts[0] != "scrypt" {
		t.Fatalf("generateKey returned %q, want scrypt$<salt>$<hash>", line)
	}

	ok, err := apikeys.CheckAuth([]string{line}, key)
	if err != nil || !ok {
		t.Fatalf("generated line did not verify its key: ok=%v err=%v", ok, err)
	}
	if ok, err := apikeys.CheckAuth([]string{line}, "some other key"); err != nil || ok {
		t.Fatalf("generated line verified a wrong key: ok=%v err=%v", ok, err)
	}

	second, err := generateKey(key)
	if err != nil {
		t.Fatalf("generateKey second time: %v", err)
	}
	if line == second {
		t.Fatal("generateKey reused the salt for the same key")
	}
}

func TestGeneratedLineLoadsFromAuthFile(t *testing.T) {
	const key = "a loaded key"

	line, err := generateKey(key)
	if err != nil {
		t.Fatalf("generateKey: %v", err)
	}

	path := filepath.Join(t.TempDir(), "authfile")
	if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
		t.Fatalf("write authfile: %v", err)
	}

	keys := apikeys.ReadAuthKeys(path)
	if ok, err := apikeys.CheckAuth(keys, key); err != nil || !ok {
		t.Fatalf("loaded generated line did not verify its key: ok=%v err=%v", ok, err)
	}
}
