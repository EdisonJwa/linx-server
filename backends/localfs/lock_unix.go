//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package localfs

import (
	"os"

	"golang.org/x/sys/unix"
)

// lockFileExclusive blocks until the advisory exclusive lock is held. EINTR is
// retried so a signal does not turn into a spurious publication failure.
func lockFileExclusive(f *os.File) error {
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX)
		if err == unix.EINTR {
			continue
		}
		return err
	}
}

func unlockFile(f *os.File) error {
	return unix.Flock(int(f.Fd()), unix.LOCK_UN)
}
