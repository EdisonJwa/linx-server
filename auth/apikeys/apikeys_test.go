package apikeys

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/scrypt"
)

// testKey is the key the legacy fixture digests below were generated from.
const testKey = "haPVipRnGJ0QovA9nyqK"

// legacyLine independently derives the old, fixed-salt auth-file line for key.
// The literal salt and parameters document the legacy format on purpose.
func legacyLine(t *testing.T, key string) string {
	t.Helper()

	digest, err := scrypt.Key([]byte(key), []byte("linx-server"), 16384, 8, 1, 32)
	if err != nil {
		t.Fatalf("legacy scrypt for key: %v", err)
	}

	return base64.StdEncoding.EncodeToString(digest)
}

func writeAuthFile(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "authfile")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write authfile: %v", err)
	}

	return path
}

func TestCheckAuthRejectsEmptyKey(t *testing.T) {
	emptyDigest := legacyLine(t, "")
	if emptyDigest == "" {
		t.Fatal("failed to derive the empty-key digest")
	}

	salted, err := GenerateKey("a real key")
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	cases := []struct {
		name string
		keys []string
	}{
		{name: "no entries", keys: nil},
		{name: "empty-key digest is the only entry", keys: []string{emptyDigest}},
		{name: "empty-key digest next to a real entry", keys: []string{emptyDigest, salted}},
		{name: "salted entry", keys: []string{salted}},
		{name: "blank and comment lines", keys: []string{"", "   ", "# comment", salted}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, err := CheckAuth(tc.keys, "")
			if err != nil {
				t.Fatalf("CheckAuth returned an error: %v", err)
			}
			if ok {
				t.Fatal("empty key authenticated")
			}
		})
	}
}

func TestCheckAuthSaltedEntry(t *testing.T) {
	line, err := GenerateKey(testKey)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	if !strings.HasPrefix(line, saltedPrefix) {
		t.Fatalf("generated line %q does not use the salted format", line)
	}
	if strings.Count(line, "$") != 2 {
		t.Fatalf("generated line %q does not have three $-separated fields", line)
	}

	if ok, err := CheckAuth([]string{line}, testKey); err != nil || !ok {
		t.Fatalf("salted entry did not verify its key: ok=%v err=%v", ok, err)
	}
	if ok, err := CheckAuth([]string{line}, "a wrong key"); err != nil || ok {
		t.Fatalf("salted entry verified a wrong key: ok=%v err=%v", ok, err)
	}

	second, err := GenerateKey(testKey)
	if err != nil {
		t.Fatalf("GenerateKey second time: %v", err)
	}
	if line == second {
		t.Fatal("two entries for the same key used the same salt")
	}
	if ok, err := CheckAuth([]string{second}, testKey); err != nil || !ok {
		t.Fatalf("second salted entry did not verify its key: ok=%v err=%v", ok, err)
	}
}

func TestCheckAuthLegacyEntry(t *testing.T) {
	legacyKeys := []string{
		"vhvZ/PT1jeTbTAJ8JdoxddqFtebSxdVb0vwPlYO+4HM=",
		"vFpNprT9wbHgwAubpvRxYCCpA2FQMAK6hFqPvAGrdZo=",
	}

	if ok, err := CheckAuth(legacyKeys, testKey); err != nil || !ok {
		t.Fatalf("legacy entry did not verify its key: ok=%v err=%v", ok, err)
	}
	if ok, err := CheckAuth(legacyKeys, "a wrong key"); err != nil || ok {
		t.Fatalf("legacy entry verified a wrong key: ok=%v err=%v", ok, err)
	}

	salted, err := GenerateKey("second key")
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	mixed := append([]string{salted}, legacyKeys...)

	if ok, err := CheckAuth(mixed, testKey); err != nil || !ok {
		t.Fatalf("mixed list did not verify the legacy key: ok=%v err=%v", ok, err)
	}
	if ok, err := CheckAuth(mixed, "second key"); err != nil || !ok {
		t.Fatalf("mixed list did not verify the salted key: ok=%v err=%v", ok, err)
	}
	if ok, err := CheckAuth(mixed, "neither key"); err != nil || ok {
		t.Fatalf("mixed list verified an unknown key: ok=%v err=%v", ok, err)
	}
}

func TestCheckAuthMalformedEntryFailsClosed(t *testing.T) {
	for _, line := range []string{"not a valid key", "scrypt$%%%$AAAA", "scrypt$"} {
		ok, err := CheckAuth([]string{line}, "some key")
		if err == nil {
			t.Fatalf("CheckAuth(%q) returned no error", line)
		}
		if ok {
			t.Fatalf("CheckAuth(%q) authenticated with a malformed entry", line)
		}
	}
}

func TestCheckAuthAcceptsLegacyLineWithTrailingCR(t *testing.T) {
	line := legacyLine(t, testKey) + "\r"
	if ok, err := CheckAuth([]string{line}, testKey); err != nil || !ok {
		t.Fatalf("legacy line with trailing CR did not verify: ok=%v err=%v", ok, err)
	}
}

func TestReadAuthKeysAcceptsSaltedLegacyBlanksAndCRLF(t *testing.T) {
	legacy := legacyLine(t, testKey)
	salted, err := GenerateKey("salted key")
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	content := "# a comment\n\n   \t  \n" + legacy + "\r\n" + salted + "\r\n"
	path := writeAuthFile(t, content)

	keys := ReadAuthKeys(path)
	if len(keys) != 2 {
		t.Fatalf("ReadAuthKeys returned %d keys, want 2: %q", len(keys), keys)
	}
	for _, key := range keys {
		if strings.ContainsRune(key, '\r') {
			t.Fatalf("ReadAuthKeys kept a carriage return: %q", key)
		}
	}

	if ok, err := CheckAuth(keys, testKey); err != nil || !ok {
		t.Fatalf("legacy entry loaded from file did not verify: ok=%v err=%v", ok, err)
	}
	if ok, err := CheckAuth(keys, "salted key"); err != nil || !ok {
		t.Fatalf("salted entry loaded from file did not verify: ok=%v err=%v", ok, err)
	}
	if ok, err := CheckAuth(keys, "unknown key"); err != nil || ok {
		t.Fatalf("loaded keys verified an unknown key: ok=%v err=%v", ok, err)
	}
}

func TestReadAuthKeysRejectsEmptyKeyDigest(t *testing.T) {
	path := writeAuthFile(t, "# keep this comment\n"+legacyLine(t, "")+"\n")

	_, err := readAuthKeys(path)
	if err == nil {
		t.Fatal("readAuthKeys accepted the empty-key digest")
	}
	if !strings.Contains(err.Error(), "line 2") {
		t.Fatalf("error does not name the line: %v", err)
	}
	if !strings.Contains(err.Error(), "empty key") {
		t.Fatalf("error does not explain the empty-key problem: %v", err)
	}
}

func TestReadAuthKeysRejectsMalformedLines(t *testing.T) {
	validSalt := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, saltLen))
	validHash := base64.StdEncoding.EncodeToString(make([]byte, scryptKeyLen))

	cases := []struct {
		name string
		line string
	}{
		{name: "arbitrary garbage", line: "not a valid key"},
		{name: "salted with invalid base64 salt", line: "scrypt$%%%$" + validHash},
		{name: "salted with empty salt", line: "scrypt$$" + validHash},
		{name: "salted with invalid base64 hash", line: "scrypt$" + validSalt + "$%%%"},
		{name: "salted with short hash", line: "scrypt$" + validSalt + "$" + base64.StdEncoding.EncodeToString(make([]byte, 16))},
		{name: "salted with missing hash", line: "scrypt$" + validSalt},
		{name: "salted with extra field", line: "scrypt$" + validSalt + "$" + validHash + "$extra"},
		{name: "legacy digest of the wrong length", line: strings.Repeat("A", 40)},
		{name: "legacy digest with invalid base64", line: strings.Repeat("!", 44)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeAuthFile(t, "# a comment\n"+tc.line+"\n")

			_, err := readAuthKeys(path)
			if err == nil {
				t.Fatalf("readAuthKeys accepted malformed line %q", tc.line)
			}
			if !strings.Contains(err.Error(), "line 2") {
				t.Fatalf("error does not name the line: %v", err)
			}
		})
	}
}

// TestReadAuthKeysExitsOnEmptyKeyDigest re-executes the test binary so it can
// observe the log.Fatal exit that the exported loader performs.
func TestReadAuthKeysExitsOnEmptyKeyDigest(t *testing.T) {
	if path := os.Getenv("LINX_APIKEYS_FATAL_AUTHFILE"); path != "" {
		ReadAuthKeys(path)
		t.Fatal("ReadAuthKeys returned for an authfile containing the empty-key digest")
	}

	path := writeAuthFile(t, legacyLine(t, "")+"\n")
	cmd := exec.Command(os.Args[0], "-test.run=^TestReadAuthKeysExitsOnEmptyKeyDigest$")
	cmd.Env = append(os.Environ(), "LINX_APIKEYS_FATAL_AUTHFILE="+path)

	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("ReadAuthKeys did not exit for the empty-key digest; output: %s", out)
	}

	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() == 0 {
		t.Fatalf("expected a non-zero exit, got %v; output: %s", err, out)
	}
	if !strings.Contains(string(out), "line 1") {
		t.Fatalf("fatal message does not name the line: %s", out)
	}
	if !strings.Contains(string(out), "empty key") {
		t.Fatalf("fatal message does not explain the empty-key problem: %s", out)
	}
}

func TestGenerateKeyRejectsEmptyAndWhitespaceOnly(t *testing.T) {
	for _, key := range []string{"", " ", "\t", "\r", "\n", " \t\r\n"} {
		if line, err := GenerateKey(key); err == nil {
			t.Fatalf("GenerateKey(%q) = %q, want an error", key, line)
		}
	}
}
