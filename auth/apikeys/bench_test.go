package apikeys

// Benchmarks for CheckAuth, the per-request API-key check. They measure how
// the cost grows with the number of entries in the auth file for each entry
// format. This is measurement code only: no production behaviour is changed.

import (
	"encoding/base64"
	"fmt"
	"slices"
	"testing"

	"golang.org/x/crypto/scrypt"
)

// benchKey is the key the matching cases authenticate with.
const benchKey = "linx-benchmark-api-key"

// benchAbsentKey is a non-empty key that no benchmark auth file contains.
const benchAbsentKey = "linx-benchmark-absent-api-key"

// benchLegacyLine derives an entry in the legacy bare-base64-digest format:
// scrypt with the fixed "linx-server" salt, N=16384 r=8 p=1, 32-byte digest.
// The constants are the package's own, so the benchmark stays correct if the
// legacy format is ever re-parameterised.
func benchLegacyLine(tb testing.TB, key string) string {
	tb.Helper()

	digest, err := scrypt.Key([]byte(key), []byte(scryptSalt), scryptN, scryptr, scryptp, scryptKeyLen)
	if err != nil {
		tb.Fatalf("legacy scrypt for key: %v", err)
	}
	return base64.StdEncoding.EncodeToString(digest)
}

// benchSaltedLine generates an entry in the current scrypt$<salt>$<hash>
// format with the package's own GenerateKey.
func benchSaltedLine(tb testing.TB, key string) string {
	tb.Helper()

	line, err := GenerateKey(key)
	if err != nil {
		tb.Fatalf("GenerateKey: %v", err)
	}
	return line
}

// BenchmarkCheckAuth measures the key check the middleware performs for auth
// files with 1, 4 and 16 entries: a set kept for the life of the server and
// asked request after request, so a key's first check derives its digest and
// the rest answer from what was learned. For each size it reports the salted
// format with a key that matches the first entry, the salted format with a key
// that matches nothing, a file of legacy bare digests with a key that matches
// the first entry, and the cold cost: a salted key that matches the last
// entry, on a set that has never seen it.
func BenchmarkCheckAuth(b *testing.B) {
	for _, n := range []int{1, 4, 16} {
		n := n

		b.Run(fmt.Sprintf("entries=%d", n), func(b *testing.B) {
			// Entries for keys other than benchKey, shared by the salted
			// cases. Generating keys uses scrypt, so it happens once per size,
			// before any timer runs.
			saltedOthers := make([]string, n)
			for i := range saltedOthers {
				saltedOthers[i] = benchSaltedLine(b, fmt.Sprintf("other-api-key-%d", i))
			}
			saltedMatchFirst := append([]string{benchSaltedLine(b, benchKey)}, saltedOthers...)
			// A key that matches the last entry only.
			lastKey := "linx-benchmark-last-api-key"
			saltedMatchLast := append(slices.Clone(saltedOthers), benchSaltedLine(b, lastKey))

			legacyMatchFirst := make([]string, n)
			legacyMatchFirst[0] = benchLegacyLine(b, benchKey)
			for i := 1; i < n; i++ {
				legacyMatchFirst[i] = benchLegacyLine(b, fmt.Sprintf("other-api-key-%d", i))
			}

			cases := []struct {
				name      string
				keys      []string
				key       string
				wantMatch bool
				cold      bool
			}{
				{"salted-match-first", saltedMatchFirst, benchKey, true, false},
				{"salted-no-match", saltedOthers, benchAbsentKey, false, false},
				{"legacy-match-first", legacyMatchFirst, benchKey, true, false},
				{"salted-match-last-cold", saltedMatchLast, lastKey, true, true},
			}

			for _, tc := range cases {
				b.Run(tc.name, func(b *testing.B) {
					b.ReportAllocs()
					if tc.cold {
						// Every iteration is a first check on a set that has
						// not seen the key: the parse is left out of the time.
						for i := 0; i < b.N; i++ {
							b.StopTimer()
							set, err := NewKeySet(tc.keys)
							if err != nil {
								b.Fatalf("NewKeySet: %v", err)
							}
							b.StartTimer()
							if ok := set.Check(tc.key); ok != tc.wantMatch {
								b.Fatalf("Check matched = %v, want %v", ok, tc.wantMatch)
							}
						}
						return
					}

					set, err := NewKeySet(tc.keys)
					if err != nil {
						b.Fatalf("NewKeySet: %v", err)
					}
					b.ResetTimer()

					for i := 0; i < b.N; i++ {
						if ok := set.Check(tc.key); ok != tc.wantMatch {
							b.Fatalf("Check matched = %v, want %v", ok, tc.wantMatch)
						}
					}
				})
			}
		})
	}
}
