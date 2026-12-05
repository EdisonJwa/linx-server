//go:build windows

package localfs

// Windows has no portable directory fsync; FlushFileBuffers on a directory
// handle is not supported. The file contents are still flushed before the
// atomic rename.
func syncDir(string) error {
	return nil
}
