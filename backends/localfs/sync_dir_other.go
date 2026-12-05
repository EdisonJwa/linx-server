//go:build !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly && !windows

package localfs

import (
	"errors"
	"os"
)

// Platforms without a known directory-sync special case still try to sync the
// directory and report a real failure.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}
