//go:build !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly && !windows

package localfs

import (
	"errors"
	"os"
)

// No portable advisory lock is available on this platform. Refusing to
// coordinate would let a publication and a cleanup pass race, so the backend
// fails closed instead of operating without a lock.
func lockFileExclusive(*os.File) error {
	return errors.New("localfs: advisory file locking is not supported on this platform")
}

func unlockFile(*os.File) error {
	return nil
}
