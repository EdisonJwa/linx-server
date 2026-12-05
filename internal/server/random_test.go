package server

import (
	"regexp"
	"testing"
)

var (
	barenameTestPattern    = regexp.MustCompile(`^[a-z0-9]{8}$`)
	deletionKeyTestPattern = regexp.MustCompile(`^[A-Za-z0-9]{30}$`)
)

func TestGenerateBarename(t *testing.T) {
	const draws = 5000

	seen := make(map[string]struct{}, draws)
	for i := 0; i < draws; i++ {
		name := generateBarename()
		if !barenameTestPattern.MatchString(name) {
			t.Fatalf("generateBarename() = %q, want 8 characters from [a-z0-9]", name)
		}
		if _, duplicate := seen[name]; duplicate {
			t.Fatalf("generateBarename() returned duplicate %q within %d draws", name, draws)
		}
		seen[name] = struct{}{}
	}
}

func TestGenerateDeleteKey(t *testing.T) {
	const draws = 2000

	seen := make(map[string]struct{}, draws)
	for i := 0; i < draws; i++ {
		key := generateDeleteKey()
		if !deletionKeyTestPattern.MatchString(key) {
			t.Fatalf("generateDeleteKey() = %q, want 30 characters from [A-Za-z0-9]", key)
		}
		if _, duplicate := seen[key]; duplicate {
			t.Fatalf("generateDeleteKey() returned duplicate %q within %d draws", key, draws)
		}
		seen[key] = struct{}{}
	}
}

func TestRandomStringUsesEveryCharacterOfAlphabet(t *testing.T) {
	const alphabet = "abc"
	seen := make(map[byte]bool, len(alphabet))
	for i := 0; i < 200; i++ {
		s := randomString(32, []byte(alphabet))
		if len(s) != 32 {
			t.Fatalf("randomString length = %d, want 32", len(s))
		}
		for j := 0; j < len(s); j++ {
			if s[j] < 'a' || s[j] > 'c' {
				t.Fatalf("randomString produced %q outside the alphabet", s)
			}
			seen[s[j]] = true
		}
	}
	for i := 0; i < len(alphabet); i++ {
		if !seen[alphabet[i]] {
			t.Fatalf("randomString never produced %q; sampling is not spread over the alphabet", alphabet[i])
		}
	}
}
