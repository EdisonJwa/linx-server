package server

import (
	"crypto/rand"
	"log"
)

// Random identifiers are generated from crypto/rand. The alphabets match the
// ones the previous random-string dependency used, so existing URL and
// delete-key expectations keep working.

const (
	// deletionKeyLength is the length of the automatically generated delete
	// key; it matches the previous random generator's NewLen(30) call.
	deletionKeyLength = 30
	// barenameLength is the length of a random uploaded file name; it matches
	// the previous generator's 8-character random bare names.
	barenameLength = 8
)

var (
	deletionKeyAlphabet = []byte("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789")
	barenameAlphabet    = []byte("abcdefghijklmnopqrstuvwxyz0123456789")
)

// randomString returns n characters drawn uniformly from alphabet using
// rejection sampling. A failure to read crypto/rand is fatal: continuing with
// predictable identifiers would silently weaken delete keys and file names.
func randomString(n int, alphabet []byte) string {
	if n <= 0 || len(alphabet) == 0 {
		return ""
	}

	out := make([]byte, n)
	buf := make([]byte, n+16)
	limit := 256 - (256 % len(alphabet))

	for i := 0; i < n; {
		if _, err := rand.Read(buf); err != nil {
			log.Fatalf("Could not read from crypto/rand: %v", err)
		}
		for _, b := range buf {
			if i >= n {
				break
			}
			if int(b) >= limit {
				continue
			}
			out[i] = alphabet[int(b)%len(alphabet)]
			i++
		}
	}

	return string(out)
}

// generateDeleteKey generates the delete key assigned to an upload that did
// not bring one.
func generateDeleteKey() string {
	return randomString(deletionKeyLength, deletionKeyAlphabet)
}

// generateBarename generates the random part of an uploaded file name.
func generateBarename() string {
	return randomString(barenameLength, barenameAlphabet)
}
