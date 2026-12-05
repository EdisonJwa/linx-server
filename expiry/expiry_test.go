package expiry

import (
	"testing"
	"time"
)

// TestIsTsExpired pins the semantics cleanup now relies on: only a timestamp
// that is genuinely in the past is expired, and NeverExpire never is.
func TestIsTsExpired(t *testing.T) {
	testcases := []struct {
		name     string
		ts       time.Time
		expected bool
	}{
		{"past", time.Now().Add(-time.Hour), true},
		{"future", time.Now().Add(time.Hour), false},
		{"never", NeverExpire, false},
		{"epoch-zero", time.Unix(0, 0), false},
	}

	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsTsExpired(tc.ts); got != tc.expected {
				t.Fatalf("IsTsExpired(%v) = %v, expected %v", tc.ts, got, tc.expected)
			}
		})
	}
}

// TestIsTsExpiredZeroTime documents the hazard behind the cleanup data-loss
// bug: a zero time.Time (the value of a metadata struct whose read failed) is
// NOT NeverExpire and reads as long expired. Callers must therefore never pass
// the zero value of a failed read - cleanup skips instead of deleting.
func TestIsTsExpiredZeroTime(t *testing.T) {
	if !IsTsExpired(time.Time{}) {
		t.Fatal("IsTsExpired(zero time) = false, expected true: cleanup's skip-on-error rule depends on knowing this")
	}
	if (time.Time{}).Equal(NeverExpire) {
		t.Fatal("zero time unexpectedly equals NeverExpire")
	}
}
