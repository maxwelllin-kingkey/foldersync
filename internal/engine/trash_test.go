package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A synced folder on another drive than the app's data (where the trash is):
// a rename cannot go there, so the file is copied and removed. On a machine
// with one drive this checks the plain rename.
func TestMoveToTrashAcrossDrives(t *testing.T) {
	here, err := os.MkdirTemp(".", "trash-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(here)
	full := filepath.Join(here, "old.txt")
	if err := os.WriteFile(full, []byte("to be deleted"), 0o644); err != nil {
		t.Fatal(err)
	}
	when := time.Date(2025, 3, 20, 15, 31, 0, 0, time.Local)
	_ = os.Chtimes(full, when, when)
	trash := filepath.Join(t.TempDir(), "trash", "old.txt")
	if err := os.MkdirAll(filepath.Dir(trash), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := moveToTrash(full, trash); err != nil {
		t.Fatalf("moveToTrash: %v", err)
	}
	if _, err := os.Stat(full); !os.IsNotExist(err) {
		t.Fatal("the file is still in the folder")
	}
	data, err := os.ReadFile(trash)
	if err != nil || string(data) != "to be deleted" {
		t.Fatalf("trash holds %q, %v", data, err)
	}
	if info, _ := os.Stat(trash); !info.ModTime().Equal(when) {
		t.Fatalf("time not kept: %v", info.ModTime())
	}
}
