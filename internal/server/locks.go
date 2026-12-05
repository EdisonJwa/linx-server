package server

import "sync"

type uploadNameLock struct {
	mu   sync.Mutex
	refs int
}

// uploadNameLockSet serializes mutations of one filename. Entries are kept
// only while held or waited on, so unrelated filenames never share the lock.
type uploadNameLockSet struct {
	mu    sync.Mutex
	locks map[string]*uploadNameLock
}

var uploadNameLocks uploadNameLockSet

// lock acquires the lock for name and returns the function that releases it.
func (l *uploadNameLockSet) lock(name string) func() {
	l.mu.Lock()
	if l.locks == nil {
		l.locks = make(map[string]*uploadNameLock)
	}
	entry := l.locks[name]
	if entry == nil {
		entry = &uploadNameLock{}
		l.locks[name] = entry
	}
	entry.refs++
	l.mu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		l.mu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(l.locks, name)
		}
		l.mu.Unlock()
	}
}
