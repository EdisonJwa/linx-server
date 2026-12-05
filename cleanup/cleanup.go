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

// lockedCleanupBackend is implemented by a backend whose lock can be held
// across the eligibility check and the delete. Without it a publication could
// land between "expired" and "delete" and the cleanup pass would remove the
// replacement. The plain interface is still accepted so tiny fakes remain
// usable; the real localfs backend always takes this path.
type lockedCleanupBackend interface {
	LockKey(key string) (release func(), err error)
	HeadLocked(key string) (backends.Metadata, error)
	ModTimeLocked(key string) (time.Time, error)
	DeleteLocked(key string) error
}

// cleanupOps is the set of operations for one key. When the backend can lock,
// every function is the locked variant and the lock is held for the whole
// decision, including the delete.
type cleanupOps struct {
	head    func(string) (backends.Metadata, error)
	modTime func(string) (time.Time, error)
	del     func(string) error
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
func (c cleaner) deleteFile(ops cleanupOps, filename string, reason string) {
	label := filename
	if reason != "" {
		label = filename + " (" + reason + ")"
	}

	if err := ops.del(filename); err != nil && !errors.Is(err, fs.ErrNotExist) {
		c.logfAlways("Failed to delete %s: %v", label, err)
		return
	}
	c.logf("Delete %s", label)
}

// run walks the listing and deletes only files whose expiry is known and past,
// or whose metadata is entirely absent (an orphan can never be served). Each
// decision, including the delete, is made while holding the same per-key lock
// a publication takes, so a replacement cannot land between the check and the
// delete. If the lock cannot be taken the file is skipped.
func (c cleaner) run() error {
	files, err := c.backend.List()
	if err != nil {
		c.logfAlways("Cleanup failed to list files, deleting nothing: %v", err)
		return err
	}

	now := time.Now()
	for _, filename := range files {
		c.cleanOne(filename, now)
	}

	return nil
}

func (c cleaner) cleanOne(filename string, now time.Time) {
	ops := cleanupOps{
		head:    c.backend.Head,
		modTime: c.backend.ModTime,
		del:     c.backend.Delete,
	}

	release := func() {}
	if locked, ok := c.backend.(lockedCleanupBackend); ok {
		var err error
		release, err = locked.LockKey(filename)
		if err != nil {
			c.logfAlways("Failed to lock %s, skipping: %v", filename, err)
			return
		}
		ops.head = locked.HeadLocked
		ops.modTime = locked.ModTimeLocked
		ops.del = locked.DeleteLocked
	}
	defer release()

	metadata, err := ops.head(filename)
	if err != nil {
		if errors.Is(err, backends.NotFoundErr) {
			// No metadata: either an orphan, which can never be served or
			// expired, or a file whose metadata is still on its way. Only one
			// that has sat like this past the grace period goes.
			if c.settled(ops, filename, now) {
				c.deleteFile(ops, filename, "no metadata")
			}
		} else {
			// Any other Head failure means the expiry is unknown. Never delete
			// on a doubt: an I/O error is not an expiry.
			c.logfAlways("Failed to read metadata for %s, skipping: %v", filename, err)
		}
		return
	}

	if expiry.IsTsExpired(metadata.Expiry) {
		c.deleteFile(ops, filename, "")
	}
}

// settled reports whether the file named filename has gone without metadata
// for longer than the grace period. An age that cannot be read is not in
// doubt: the file is kept.
func (c cleaner) settled(ops cleanupOps, filename string, now time.Time) bool {
	modified, err := ops.modTime(filename)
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
