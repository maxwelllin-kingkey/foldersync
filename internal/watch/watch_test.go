package watch

import (
	"context"
	"os"
	"path/filepath"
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

	seen := map[string]int{}
	count := 0
	deadline := time.After(5 * time.Second)
	for seen["big.bin"] == 0 || seen["sub/new.txt"] == 0 || seen["gone.txt"] == 0 {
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
	for _, want := range []string{"big.bin", "sub/new.txt", "gone.txt"} {
		if seen[want] == 0 {
			t.Errorf("%s not reported: %v", want, seen)
		}
	}
	// 1000 writes do not become 1000 batches.
	if seen["big.bin"] > 20 || count > 20 {
		t.Fatalf("not coalesced: big.bin in %d batches, %d batches", seen["big.bin"], count)
	}
}
