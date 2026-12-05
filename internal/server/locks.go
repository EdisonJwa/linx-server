package server

import (
	"hash/fnv"
	"sync"
)

// uploadLockStripes is the number of mutexes used to serialize uploads by
// filename. Distinct names that hash to the same stripe are serialized too,
// which is harmless.
const uploadLockStripes = 256

// uploadNameLockSet is a striped keyed lock. It serializes processUpload's
// existence check, delete-key authorization and storage write for a filename
// so two concurrent uploads of the same new name cannot both pass the check
// and overwrite each other.
type uploadNameLockSet struct {
	stripes [uploadLockStripes]sync.Mutex
}

var uploadNameLocks uploadNameLockSet

// lock acquires the lock for name and returns the function that releases it.
func (l *uploadNameLockSet) lock(name string) func() {
	h := fnv.New32a()
	_, _ = h.Write([]byte(name))
	m := &l.stripes[h.Sum32()%uint32(len(l.stripes))]
	m.Lock()
	return m.Unlock
}
