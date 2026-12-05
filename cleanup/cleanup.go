package cleanup

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"time"

	"github.com/andreimarcu/linx-server/backends"
	"github.com/andreimarcu/linx-server/backends/localfs"
	"github.com/andreimarcu/linx-server/expiry"
)

// cleanupBackend is the part of a storage backend that cleanup needs. Keeping
// it narrow lets the deletion policy be tested against an in-memory backend.
type cleanupBackend interface {
	List() ([]string, error)
	Head(key string) (backends.Metadata, error)
	ModTime(key string) (time.Time, error)
	Delete(key string) error
}

// orphanGrace is how long a stored file may sit without metadata before
// cleanup removes it. A file is stored a moment before its metadata is
// written, and an upload still arriving lives in a temporary file that has
// none, so only a file that has lacked metadata for this long is an orphan.
const orphanGrace = time.Hour

// cleaner applies the cleanup deletion policy to one backend.
type cleaner struct {
	backend cleanupBackend
	noLogs  bool
}

// logf reports a routine action (a deletion). -nologs silences these.
func (c cleaner) logf(format string, args ...any) {
	if !c.noLogs {
		log.Printf(format, args...)
	}
}

// logfAlways reports a problem: a failed listing, unreadable metadata or a
// failed delete. These are never silenced, because they mean the store was not
// fully cleaned and data may have been kept on purpose.
func (c cleaner) logfAlways(format string, args ...any) {
	log.Printf(format, args...)
}

// deleteFile removes a file the policy has already decided to delete. A
// not-exist error means the goal is already met, so it is not reported.
func (c cleaner) deleteFile(filename string, reason string) {
	label := filename
	if reason != "" {
		label = filename + " (" + reason + ")"
	}

	if err := c.backend.Delete(filename); err != nil && !errors.Is(err, fs.ErrNotExist) {
		c.logfAlways("Failed to delete %s: %v", label, err)
		return
	}
	c.logf("Delete %s", label)
}

// run walks the listing and deletes only files whose expiry is known and past,
// or whose metadata is entirely absent (an orphan can never be served).
func (c cleaner) run() error {
	files, err := c.backend.List()
	if err != nil {
		c.logfAlways("Cleanup failed to list files, deleting nothing: %v", err)
		return err
	}

	now := time.Now()
	for _, filename := range files {
		metadata, err := c.backend.Head(filename)
		if err != nil {
			if errors.Is(err, backends.NotFoundErr) {
				// No metadata: either an orphan, which can never be served or
				// expired, or a file whose metadata is still on its way. Only
				// one that has sat like this past the grace period goes.
				if c.settled(filename, now) {
					c.deleteFile(filename, "no metadata")
				}
			} else {
				// Any other Head failure means the expiry is unknown. Never
				// delete on a doubt: an I/O error is not an expiry.
				c.logfAlways("Failed to read metadata for %s, skipping: %v", filename, err)
			}
			continue
		}

		if expiry.IsTsExpired(metadata.Expiry) {
			c.deleteFile(filename, "")
		}
	}

	return nil
}

// settled reports whether the file named filename has gone without metadata
// for longer than the grace period. An age that cannot be read is not in
// doubt: the file is kept.
func (c cleaner) settled(filename string, now time.Time) bool {
	modified, err := c.backend.ModTime(filename)
	if err != nil {
		if !errors.Is(err, backends.NotFoundErr) {
			c.logfAlways("Failed to read the age of %s, skipping: %v", filename, err)
		}
		return false
	}
	return now.Sub(modified) > orphanGrace
}

// Cleanup deletes stored files that are known to be expired, plus orphaned
// files that have had no metadata for longer than the grace period. It never
// deletes a file whose metadata could not be read, nor one that may still be
// an upload in progress.
//
// A listing failure is logged and returned; it is not fatal, so the periodic
// cleanup goroutine keeps running and linx-cleanup can exit non-zero.
func Cleanup(filesDir string, metaDir string, noLogs bool) error {
	c := cleaner{noLogs: noLogs}

	// Without a readable metadata directory every stored file would look like
	// an orphan and the whole store would be deleted. Treat that as the
	// environmental fault it is and delete nothing this cycle.
	metaInfo, err := os.Stat(metaDir)
	if err != nil {
		c.logfAlways("Cleanup failed to access metadata directory %s, deleting nothing: %v", metaDir, err)
		return err
	}
	if !metaInfo.IsDir() {
		err := &os.PathError{Op: "stat", Path: metaDir, Err: errors.New("not a directory")}
		c.logfAlways("Cleanup failed to access metadata directory %s, deleting nothing: %v", metaDir, err)
		return err
	}

	c.backend = localfs.NewLocalfsBackend(metaDir, filesDir)
	return c.run()
}

func PeriodicCleanup(minutes time.Duration, filesDir string, metaDir string, noLogs bool) {
	if minutes <= 0 {
		// time.NewTicker panics on a non-positive interval; a background
		// maintenance loop must never take the server down.
		log.Printf("Cleanup disabled: interval %v is not positive", minutes)
		return
	}

	ticker := time.NewTicker(minutes)
	defer ticker.Stop()

	for range ticker.C {
		if err := Cleanup(filesDir, metaDir, noLogs); err != nil {
			log.Printf("Cleanup failed, next attempt in %v: %v", minutes, err)
		}
	}
}
