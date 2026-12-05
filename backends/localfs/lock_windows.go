//go:build windows

package localfs

import (
	"os"

	"golang.org/x/sys/windows"
)

// lockFileExclusive takes an exclusive byte-range lock. Without
// LOCKFILE_FAIL_IMMEDIATELY LockFileEx waits for a conflicting holder, which is
// what a publication or cleanup pass needs.
func lockFileExclusive(f *os.File) error {
	var overlapped windows.Overlapped
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &overlapped)
}

func unlockFile(f *os.File) error {
	var overlapped windows.Overlapped
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &overlapped)
}
