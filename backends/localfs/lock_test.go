package localfs

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const (
	lockHelperEnv     = "LINX_LOCALFS_LOCK_HELPER"
	lockHelperMeta    = "LINX_LOCALFS_LOCK_HELPER_META"
	lockHelperFiles   = "LINX_LOCALFS_LOCK_HELPER_FILES"
	lockHelperSignal  = "LINX_LOCALFS_LOCK_HELPER_SIGNAL"
	lockHelperRelease = "LINX_LOCALFS_LOCK_HELPER_RELEASE"
)

// TestLockKeyCrossProcessSerializes proves the lock is a filesystem lock, not
// only an in-process mutex: a child process holds it while the parent tries to
// take the same key. This exercises flock on Unix and LockFileEx on Windows.
func TestLockKeyCrossProcessSerializes(t *testing.T) {
	if os.Getenv(lockHelperEnv) == "1" {
		t.Skip("helper process")
	}

	root := t.TempDir()
	metaDir := filepath.Join(root, "meta")
	filesDir := filepath.Join(root, "files")
	for _, dir := range []string{metaDir, filesDir} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatalf("creating %s: %v", dir, err)
		}
	}
	signal := filepath.Join(root, "locked")
	release := filepath.Join(root, "release")

	cmd := exec.Command(os.Args[0], "-test.run=^TestLockCrossProcessHelper$")
	cmd.Env = append(os.Environ(),
		lockHelperEnv+"=1",
		lockHelperMeta+"="+metaDir,
		lockHelperFiles+"="+filesDir,
		lockHelperSignal+"="+signal,
		lockHelperRelease+"="+release,
	)
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting the lock helper: %v", err)
	}
	waitHelper := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(waitHelper)
	}()

	defer func() {
		os.WriteFile(release, []byte("release"), 0600)
		<-waitHelper
	}()

	if !waitForPath(t, signal, waitHelper, 10*time.Second) {
		t.Fatalf("helper did not take the lock: %s", output.String())
	}

	backend := NewLocalfsBackend(metaDir, filesDir)
	acquired := make(chan error, 1)
	go func() {
		unlock, err := backend.LockKey("k.txt")
		if err == nil {
			unlock()
		}
		acquired <- err
	}()

	select {
	case err := <-acquired:
		t.Fatalf("LockKey succeeded while another process held it (err %v)", err)
	case <-time.After(200 * time.Millisecond):
	}

	if err := os.WriteFile(release, []byte("release"), 0600); err != nil {
		t.Fatalf("releasing the helper: %v", err)
	}
	select {
	case err := <-acquired:
		if err != nil {
			t.Fatalf("LockKey after the other process released: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("LockKey stayed blocked after the other process released")
	}
}

// TestLockCrossProcessHelper takes the lock, signals the parent and releases
// when asked. It only runs in the child process started above.
func TestLockCrossProcessHelper(t *testing.T) {
	if os.Getenv(lockHelperEnv) != "1" {
		t.Skip("only runs as the cross-process helper")
	}

	backend := NewLocalfsBackend(os.Getenv(lockHelperMeta), os.Getenv(lockHelperFiles))
	unlock, err := backend.LockKey("k.txt")
	if err != nil {
		t.Fatalf("helper LockKey: %v", err)
	}
	defer unlock()

	if err := os.WriteFile(os.Getenv(lockHelperSignal), []byte("locked"), 0600); err != nil {
		t.Fatalf("helper signal: %v", err)
	}

	release := os.Getenv(lockHelperRelease)
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(release); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("helper timed out waiting for release")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitForPath(t *testing.T, path string, helperExited <-chan struct{}, timeout time.Duration) bool {
	t.Helper()

	deadline := time.Now().Add(timeout)
	for {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		select {
		case <-helperExited:
			return false
		default:
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Arbitrary request names must not create a lock file per name: the on-disk
// paths come from a fixed power-of-two shard range.
func TestLockPathUsesBoundedShards(t *testing.T) {
	b := newTestBackend(t)

	paths := make(map[string]struct{})
	for i := 0; i < 20000; i++ {
		paths[b.lockPath(fmt.Sprintf("never-stored-%d.txt", i))] = struct{}{}
	}
	if len(paths) == 0 || len(paths) > lockShardCount {
		t.Fatalf("lock paths used %d files, want between 1 and %d", len(paths), lockShardCount)
	}

	if b.lockPath("same-key") != b.lockPath("same-key") {
		t.Fatal("the lock path for one key is not stable")
	}
}
