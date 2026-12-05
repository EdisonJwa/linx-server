//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package localfs

import (
	"errors"
	"os"
	"syscall"
)

// syncDir makes a rename in dir durable. Filesystems that do not support
// syncing a directory (or report that through EINVAL/ENOTSUP) are tolerated:
// the file itself was already synced and the rename is still atomic.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	syncErr := d.Sync()
	closeErr := d.Close()

	if errors.Is(syncErr, syscall.EINVAL) || errors.Is(syncErr, syscall.ENOTSUP) {
		syncErr = nil
	}
	return errors.Join(syncErr, closeErr)
}
