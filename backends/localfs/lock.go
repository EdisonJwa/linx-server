package localfs

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash/fnv"
	"os"
	"path"
	"strconv"
	"sync"
)

const (
	// lockDirName and journalDirName live under the metadata directory. They
	// hold process coordination state, never a stored file or record, so the
	// legacy files/<key> and meta/<key> layout is unchanged.
	lockDirName    = ".linx-locks"
	journalDirName = ".linx-pending"

	// lockShardCount bounds the number of on-disk lock files. A request may
	// name any key, so one file per key would let arbitrary GETs create files
	// without bound. Keys that share a shard are serialized together; the
	// operations held under a lock are short (metadata read/write and rename).
	lockShardCount = 1024

	// keyLockStripes serializes operations on one key inside this process.
	// Advisory file locks are not reliably reentrant across handles in one
	// process, so the in-process stripe is acquired first and always held for
	// as long as the file lock is.
	keyLockStripes = 256
)

var keyLockStripesMu [keyLockStripes]sync.Mutex

func keyID(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// lockShard maps a key into the fixed lock-file range.
func lockShard(key string) uint32 {
	sum := sha256.Sum256([]byte(key))
	return binary.BigEndian.Uint32(sum[:4]) & (lockShardCount - 1)
}

func inProcessKeyLock(key string) func() {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	m := &keyLockStripesMu[h.Sum32()%uint32(len(keyLockStripesMu))]
	m.Lock()
	return m.Unlock
}

func (b LocalfsBackend) lockPath(key string) string {
	return path.Join(b.metaPath, lockDirName, strconv.FormatUint(uint64(lockShard(key)), 10)+".lock")
}

// acquireFileLock opens the stable per-key lock file and takes its exclusive
// advisory lock. The descriptor stays open until the returned release runs.
func (b LocalfsBackend) acquireFileLock(key string) (*os.File, error) {
	dir := path.Join(b.metaPath, lockDirName)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}

	f, err := os.OpenFile(b.lockPath(key), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if err := lockFileExclusive(f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// LockKey serializes publication, deletion and expiry cleanup of one key
// across goroutines and across processes sharing the store. Both the server
// and linx-cleanup derive the same lock file from the metadata directory, so
// a file deleted by one cannot race a replacement stored by the other.
//
// The lock is advisory: it coordinates writers that use this backend, not an
// arbitrary process that ignores it.
func (b LocalfsBackend) LockKey(key string) (release func(), err error) {
	unlockProcess := inProcessKeyLock(key)

	f, err := b.acquireFileLock(key)
	if err != nil {
		unlockProcess()
		return nil, err
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			_ = unlockFile(f)
			_ = f.Close()
			unlockProcess()
		})
	}, nil
}
