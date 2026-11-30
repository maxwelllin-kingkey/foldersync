//go:build windows

package win

import (
	"os"
	"path/filepath"
	"testing"
)

// The uninstaller's copy removes the app's own folder and nothing else.
func TestFinishRemoveOnlyTheInstalledFolder(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	in := Install{Name: "FolderSyncRemoveTest"}
	_ = os.MkdirAll(in.Dir(), 0o755)
	_ = os.WriteFile(filepath.Join(in.Dir(), "FolderSyncRemoveTest.exe"), []byte("x"), 0o644)
	other := t.TempDir()
	if err := in.FinishRemove(other); err == nil {
		t.Fatal("removed a folder that is not the installed one")
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("the other folder is gone")
	}
	if err := in.FinishRemove(in.Dir() + `\`); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(in.Dir()); !os.IsNotExist(err) {
		t.Fatal("the installed folder is still there")
	}
}
