package update

import (
	"os"
	"path/filepath"
	"testing"
)

// An exe.old still in use (an earlier version that has not ended) used to
// stop every update and every install over it ("Access is denied"): the
// program is now moved to a name of its own, and Tidy removes it later.
func TestMoveAsideWhileOldInUse(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "FolderSync.exe")
	if err := os.WriteFile(exe, []byte("current"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe+".old", []byte("older"), 0o755); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(exe + ".old") // open without delete sharing: it cannot be removed
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(exe + ".old"); err == nil {
		t.Skip("this file system lets an open file be removed")
	}
	aside, err := MoveAside(exe)
	if err != nil {
		t.Fatalf("MoveAside: %v", err)
	}
	if aside == exe+".old" {
		t.Fatal("moved onto the file in use")
	}
	if err := os.WriteFile(exe, []byte("new"), 0o755); err != nil {
		t.Fatalf("the new program cannot take its place: %v", err)
	}
	held.Close()
	Tidy(exe)
	left, _ := filepath.Glob(exe + ".old*")
	if len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}
