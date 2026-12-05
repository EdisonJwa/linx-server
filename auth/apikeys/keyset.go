package apikeys

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"log"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// What a server remembers about the keys it is asked about, and for how long.
//
// A key check is a scrypt derivation, about 23 ms and 16 MiB of memory work
// for each salted entry in the auth file. On an instance with an auth file
// every write request pays it, so the verdict is kept for a while.
const (
	// verifiedFor: a key that matched is accepted again without deriving.
	verifiedFor = 5 * time.Minute
	// refusedFor: a key that matched nothing is refused again without trying
	// every entry, so a flood of one wrong key costs one derivation.
	refusedFor = 30 * time.Second
	// The most keys remembered of each kind.
	maxVerified, maxRefused = 1024, 4096
	// scryptWait: how long a check waits for its turn to derive before it
	// gives up and refuses.
	scryptWait = 5 * time.Second
)

// keySum identifies a presented key in the caches by its hash, so a key is
// not kept in the clear a moment longer than the request itself.
type keySum = [sha256.Size]byte

// KeySet is an auth file parsed once. Check is safe for concurrent use.
type KeySet struct {
	// entries, the most recently matched first: a key in use is then found
	// with one derivation, whatever line it has in the file.
	mu       sync.Mutex
	entries  []authEntry
	verified map[keySum]time.Time
	refused  map[keySum]time.Time

	// slots bounds the derivations running at once, and with them the memory
	// and processor time a flood of wrong keys can take.
	slots chan struct{}
	wait  time.Duration
	now   func() time.Time
}

// scryptSlots is how many derivations may run at once.
func scryptSlots() int {
	n := min(runtime.GOMAXPROCS(0), 4)
	return max(n, 1)
}

// NewKeySet parses auth-file lines, as readAuthKeys loads them. A malformed
// line is an error; nothing is authenticated by a set that fails to load.
func NewKeySet(lines []string) (*KeySet, error) {
	set := &KeySet{
		verified: make(map[keySum]time.Time),
		refused:  make(map[keySum]time.Time),
		slots:    make(chan struct{}, scryptSlots()),
		wait:     scryptWait,
		now:      time.Now,
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		entry, err := parseAuthLine(line)
		if err != nil {
			return nil, err
		}
		set.entries = append(set.entries, entry)
	}

	return set, nil
}

// LoadAuthKeys reads an auth file into a KeySet.
func LoadAuthKeys(authFile string) (*KeySet, error) {
	lines, err := readAuthKeys(authFile)
	if err != nil {
		return nil, err
	}
	set, err := NewKeySet(lines)
	if err != nil {
		return nil, fmt.Errorf("Malformed auth key in %s: %v", authFile, err)
	}
	return set, nil
}

// MustLoadAuthKeys is LoadAuthKeys for start-up: a file that cannot be read
// or parsed ends the program.
func MustLoadAuthKeys(authFile string) *KeySet {
	set, err := LoadAuthKeys(authFile)
	if err != nil {
		log.Fatal(err)
	}
	return set
}

// Check reports whether key matches an entry of the set. The empty key never
// matches. The first check of a key derives its digest against the entries; a
// check soon after answers from what was learned.
func (s *KeySet) Check(key string) bool {
	// An absent or empty key is never a credential. Without this guard a
	// legacy digest of the empty string would authenticate key-less requests.
	if key == "" {
		return false
	}

	sum := sha256.Sum256([]byte(key))

	s.mu.Lock()
	now := s.now()
	if until, ok := s.verified[sum]; ok {
		if now.Before(until) {
			s.mu.Unlock()
			return true
		}
		delete(s.verified, sum)
	}
	if until, ok := s.refused[sum]; ok {
		if now.Before(until) {
			s.mu.Unlock()
			return false
		}
		delete(s.refused, sum)
	}
	s.mu.Unlock()

	matched, gaveUp := s.match(key)
	if gaveUp {
		// The key was never tried: nothing was learned about it.
		return false
	}
	s.remember(sum, matched, now)
	return matched
}

// match derives the key's digest against every entry until one matches. It
// gives up when no derivation slot frees up in time.
func (s *KeySet) match(key string) (matched, gaveUp bool) {
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-time.After(s.wait):
		return false, true
	}

	s.mu.Lock()
	entries := slices.Clone(s.entries)
	s.mu.Unlock()

	// Legacy entries share one salt, so their digest of the key is derived once.
	var legacyDigest []byte
	for _, entry := range entries {
		digest := legacyDigest
		if entry.salted || digest == nil {
			var err error
			digest, err = hashKey(key, entry.salt)
			if err != nil {
				log.Printf("apikeys: could not derive a key's digest, refusing it: %v", err)
				return false, false
			}
			if !entry.salted {
				legacyDigest = digest
			}
		}
		if subtle.ConstantTimeCompare(digest, entry.digest) == 1 {
			s.promote(entry)
			return true, false
		}
	}

	return false, false
}

// promote moves a matched entry to the front, where the next check tries it
// first.
func (s *KeySet) promote(entry authEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()

	i := slices.IndexFunc(s.entries, func(other authEntry) bool {
		return other.salted == entry.salted && bytes.Equal(other.salt, entry.salt) && bytes.Equal(other.digest, entry.digest)
	})
	if i <= 0 {
		return
	}
	s.entries = slices.Delete(s.entries, i, i+1)
	s.entries = append([]authEntry{entry}, s.entries...)
}

// remember keeps a verdict for its time. A cache that is full of live verdicts
// keeps no more until some of them run out.
func (s *KeySet) remember(sum keySum, matched bool, now time.Time) {
	cache, limit, forHowLong := s.refused, maxRefused, refusedFor
	if matched {
		cache, limit, forHowLong = s.verified, maxVerified, verifiedFor
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if len(cache) >= limit {
		for key, until := range cache {
			if !now.Before(until) {
				delete(cache, key)
			}
		}
		if len(cache) >= limit {
			return
		}
	}
	cache[sum] = now.Add(forHowLong)
}

// CheckAuth reports whether key matches one of the auth-file lines. It parses
// the lines on every call, so a caller that checks more than once keeps a
// KeySet from NewKeySet or LoadAuthKeys instead.
func CheckAuth(authKeys []string, key string) (bool, error) {
	set, err := NewKeySet(authKeys)
	if err != nil {
		return false, err
	}
	return set.Check(key), nil
}
