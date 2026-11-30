//go:build windows

package cloud

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A reader hammering the file while it is installed reads it at every step
// but the rename itself, where Windows holds the name for an instant.
func TestReadsDuringInstall(t *testing.T) {
	if !Available() {
		t.Skip("no Cloud Files API")
	}
	root := filepath.Join(t.TempDir(), "SyncRoot")
	_ = os.MkdirAll(filepath.Join(root, "docs"), 0o755)
	if err := Register(root, "FolderSyncTest", "0.1"); err != nil {
		t.Fatal(err)
	}
	defer Unregister(root)
	target := filepath.Join(root, "docs", "a.txt")
	// No placeholder first: a dehydrated one cannot be read with no provider connected.
	var step atomic.Value
	step.Store("absent")
	var failures sync.Map
	stop := make(chan struct{})
	var wait sync.WaitGroup
	wait.Add(1)
	go func() {
		defer wait.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if _, err := os.Stat(target); err == nil {
				if _, err := os.ReadFile(target); err != nil && step.Load() != "rename" {
					failures.Store(step.Load().(string)+": "+err.Error(), true)
				}
			}
		}
	}()
	time.Sleep(20 * time.Millisecond)
	partial := target + ".dropsync-part"
	_ = os.WriteFile(partial, []byte("bytes"), 0o644)
	step.Store("convert partial")
	_ = Convert(partial, false)
	step.Store("rename")
	_ = os.Rename(partial, target)
	step.Store("chtimes")
	stamp := time.Now().Add(-time.Hour)
	_ = os.Chtimes(target, stamp, stamp)
	step.Store("set in sync")
	_ = SetInSync(target, true)
	step.Store("dir in sync")
	_ = Convert(filepath.Join(root, "docs"), true)
	step.Store("done")
	time.Sleep(50 * time.Millisecond)
	close(stop)
	wait.Wait()
	failures.Range(func(key, _ any) bool { t.Errorf("read failed during %v", key); return true })
}
