package apikeys

import (
	"bytes"
	"sync"
	"testing"
	"time"
)

// newTestKeySet parses lines into a set whose clock stands still. The second
// result moves that clock forward.
func newTestKeySet(t *testing.T, lines ...string) (*KeySet, func(time.Duration)) {
	t.Helper()

	set, err := NewKeySet(lines)
	if err != nil {
		t.Fatalf("NewKeySet: %v", err)
	}
	clock := time.Unix(1_700_000_000, 0)
	set.now = func() time.Time { return clock }
	return set, func(d time.Duration) { clock = clock.Add(d) }
}

// A verdict is kept for its time and no longer: a key that matched goes on
// being accepted without a derivation, and one that matched nothing goes on
// being refused, until what was learned runs out.
func TestKeySetRemembersVerdictsForTheirTime(t *testing.T) {
	matched, tick := newTestKeySet(t, benchSaltedLine(t, "the key"))

	if !matched.Check("the key") {
		t.Fatal("a matching key was refused")
	}
	// The set now holds nothing that matches: only the remembered verdict
	// can accept the key.
	matched.entries = nil
	if !matched.Check("the key") {
		t.Fatal("a key verified a moment ago was refused before its time ran out")
	}
	tick(verifiedFor)
	if matched.Check("the key") {
		t.Fatal("a key was still accepted after what was learned had run out")
	}

	refused, refuseTick := newTestKeySet(t, benchSaltedLine(t, "another key"))
	if refused.Check("the key") {
		t.Fatal("a key that matches nothing was accepted")
	}
	// The set now holds the key itself: only the remembered refusal can
	// refuse it.
	refused.entries = matchedEntries(t, "the key")
	if refused.Check("the key") {
		t.Fatal("a refused key was accepted before its time ran out")
	}
	refuseTick(refusedFor)
	if !refused.Check("the key") {
		t.Fatal("a key was still refused after what was learned had run out")
	}
}

func matchedEntries(t *testing.T, key string) []authEntry {
	t.Helper()

	set, err := NewKeySet([]string{benchSaltedLine(t, key)})
	if err != nil {
		t.Fatalf("NewKeySet: %v", err)
	}
	return set.entries
}

// A key that is in use is derived against one entry on its later checks,
// whatever line it has in the file: the entry it matched moves to the front.
func TestKeySetTriesTheMatchedEntryFirst(t *testing.T) {
	lines := make([]string, 0, 4)
	for _, key := range []string{"first", "second", "third", "fourth"} {
		lines = append(lines, benchSaltedLine(t, key))
	}
	set, tick := newTestKeySet(t, lines...)
	last := set.entries[len(set.entries)-1]

	if !set.Check("fourth") {
		t.Fatal("the key of the last entry was refused")
	}
	if front := set.entries[0]; !bytes.Equal(front.salt, last.salt) || !bytes.Equal(front.digest, last.digest) {
		t.Fatal("the matched entry did not move to the front")
	}

	tick(verifiedFor)
	// Still accepted after the verdict ran out, now on the first derivation.
	if !set.Check("fourth") {
		t.Fatal("the key of the last entry was refused on a later check")
	}
}

// The caches hold a bounded number of keys.
func TestKeySetCachesAreBounded(t *testing.T) {
	set, tick := newTestKeySet(t, benchSaltedLine(t, "the one key"))

	now := set.now()
	for i := 0; i < maxRefused+50; i++ {
		set.remember(keySum{byte(i), byte(i >> 8)}, false, now)
	}
	for i := 0; i < maxVerified+50; i++ {
		set.remember(keySum{byte(i), byte(i >> 8), 1}, true, now)
	}
	if len(set.refused) > maxRefused || len(set.verified) > maxVerified {
		t.Fatalf("refused %d, verified %d: past the bounds %d and %d", len(set.refused), len(set.verified), maxRefused, maxVerified)
	}

	// What has run out makes room.
	tick(time.Hour)
	set.remember(keySum{9, 9}, false, set.now())
	if _, kept := set.refused[keySum{9, 9}]; !kept {
		t.Fatal("a verdict was not kept once the expired ones were dropped")
	}
}

// A check that cannot get a derivation slot in time is refused and teaches the
// set nothing: the same key is accepted once there is room again.
func TestKeySetGivesUpWithoutASlotAndLearnsNothing(t *testing.T) {
	set, _ := newTestKeySet(t, benchSaltedLine(t, "the key"))
	set.slots = make(chan struct{}, 1)
	set.wait = 20 * time.Millisecond

	set.slots <- struct{}{} // taken by another check
	if set.Check("the key") {
		t.Fatal("a check that never derived anything accepted a key")
	}
	set.mu.Lock()
	refused := len(set.refused)
	set.mu.Unlock()
	if refused != 0 {
		t.Fatalf("a check that gave up left %d refused verdicts behind", refused)
	}

	<-set.slots
	if !set.Check("the key") {
		t.Fatal("the key was refused once a slot was free")
	}
}

func TestKeySetNeverAcceptsTheEmptyKey(t *testing.T) {
	set, _ := newTestKeySet(t, benchSaltedLine(t, "a key"), benchSaltedLine(t, "another key"))
	if set.Check("") {
		t.Fatal("the empty key was accepted")
	}
}

// Legacy and salted lines in one file, comments and blank lines between them.
func TestKeySetMixedFormats(t *testing.T) {
	set, _ := newTestKeySet(t,
		"# a comment",
		benchLegacyLine(t, "legacy one"),
		"",
		benchSaltedLine(t, "salted one"),
		benchLegacyLine(t, "legacy two"),
	)
	for _, key := range []string{"legacy one", "salted one", "legacy two"} {
		if !set.Check(key) {
			t.Errorf("%q was refused", key)
		}
	}
	if set.Check("legacy three") || set.Check("") {
		t.Error("a key that is not in the file was accepted")
	}
}

func TestNewKeySetRefusesAMalformedLine(t *testing.T) {
	if _, err := NewKeySet([]string{"not base64 at all!"}); err == nil {
		t.Fatal("NewKeySet accepted a malformed line")
	}
}

// Many checks at once stay correct and never run more derivations than slots.
func TestKeySetConcurrentChecks(t *testing.T) {
	lines := []string{benchSaltedLine(t, "shared key"), benchLegacyLine(t, "legacy key")}
	for i := 0; i < 8; i++ {
		lines = append(lines, benchSaltedLine(t, "key "+string(rune('a'+i))))
	}
	set, err := NewKeySet(lines)
	if err != nil {
		t.Fatalf("NewKeySet: %v", err)
	}
	if cap(set.slots) != scryptSlots() {
		t.Fatalf("derivation slots = %d, want %d", cap(set.slots), scryptSlots())
	}
	// Under the race detector a derivation is many times slower; this test is
	// about correctness under contention, not about giving up (the test above
	// covers that).
	set.wait = time.Hour

	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for round := 0; round < 4; round++ {
				key := "shared key"
				switch i % 4 {
				case 1:
					key = "legacy key"
				case 2:
					key = "key " + string(rune('a'+i%8))
				case 3:
					key = "no such key"
				}
				want := key != "no such key"
				if got := set.Check(key); got != want {
					t.Errorf("Check(%q) = %v, want %v", key, got, want)
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestScryptSlotsIsAtLeastOneAndAtMostFour(t *testing.T) {
	if n := scryptSlots(); n < 1 || n > 4 {
		t.Fatalf("scryptSlots = %d, want between 1 and 4", n)
	}
}
