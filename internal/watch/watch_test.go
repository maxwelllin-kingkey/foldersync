package watch

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// The Mac's watcher (poll.go, testable everywhere): a new file, a changed
// one, one in a new subfolder and a removed one are reported; nothing when
// nothing changed.
func TestPollReportsChanges(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "kept.txt"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "changed.txt"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "gone.txt"), []byte("x"), 0o644)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	batches, err := poll(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(root, "changed.txt"), []byte("longer"), 0o644)
	_ = os.Remove(filepath.Join(root, "gone.txt"))
	_ = os.MkdirAll(filepath.Join(root, "sub"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "sub", "new.txt"), []byte("x"), 0o644)
	seen := map[string]bool{}
	deadline := time.After(10 * time.Second)
	for !(seen["changed.txt"] && seen["gone.txt"] && seen["sub/new.txt"]) {
		select {
		case batch := <-batches:
			for _, path := range batch.Paths {
				seen[path] = true
			}
		case <-deadline:
			t.Fatalf("paths seen %v", seen)
		}
	}
	if seen["kept.txt"] {
		t.Fatalf("an unchanged file was reported: %v", seen)
	}
}

// Many writes to one file, a new file in a subfolder and a removal arrive as
// a few batches of paths, the large file's thousand writes as one path.
func TestWatchReportsPathsCoalesced(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	batches, err := Watch(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	// The first read is armed in the background; changes before it are not reported.
	time.Sleep(300 * time.Millisecond)
	_ = os.MkdirAll(filepath.Join(root, "sub"), 0o755)
	big, _ := os.Create(filepath.Join(root, "big.bin"))
	chunk := make([]byte, 4096)
	for i := 0; i < 1000; i++ {
		_, _ = big.Write(chunk)
		_ = big.Sync()
	}
	_ = big.Close()
	_ = os.WriteFile(filepath.Join(root, "sub", "new.txt"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "gone.txt"), []byte("x"), 0o644)
	_ = os.Remove(filepath.Join(root, "gone.txt"))

	// Looking now and then (the Mac) never sees a file made and removed
	// between two looks; there is nothing to sync for it either.
	notified := runtime.GOOS == "windows" || runtime.GOOS == "linux"
	want := []string{"big.bin", "sub/new.txt"}
	if notified {
		want = append(want, "gone.txt")
	}
	seen := map[string]int{}
	count := 0
	deadline := time.After(10 * time.Second)
	missing := func() bool {
		for _, path := range want {
			if seen[path] == 0 {
				return true
			}
		}
		return false
	}
	for missing() {
		select {
		case batch := <-batches:
			count++
			for _, path := range batch.Paths {
				seen[path]++
			}
		case <-deadline:
			t.Fatalf("paths seen %v", seen)
		}
	}
	// 1000 writes do not become 1000 batches.
	if seen["big.bin"] > 20 || count > 20 {
		t.Fatalf("not coalesced: big.bin in %d batches, %d batches", seen["big.bin"], count)
	}
}
