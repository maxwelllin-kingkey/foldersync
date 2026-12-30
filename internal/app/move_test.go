package app

import (
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"streaming-cdn-sync/internal/engine"
)

// A folder that would sync into itself, or that another part of the app
// writes to, is refused; a name that only looks different (a junction) too.
func TestFolderConflict(t *testing.T) {
	base := t.TempDir()
	mine := filepath.Join(base, "Mine")
	accept := filepath.Join(base, "Received")
	other := filepath.Join(base, "OtherRoom")
	free := filepath.Join(base, "Free")
	for _, dir := range []string{filepath.Join(mine, "sub"), accept, other, free} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	config := Config{Room: "roomaaaaaa", AcceptRoot: accept,
		Folders:     []engine.FolderConfig{{ID: "m", Name: "Mine", Path: mine}},
		RoomFolders: map[string][]engine.FolderConfig{"roombbbbbb": {{ID: "o", Name: "Other", Path: other}}}}
	appDir := filepath.Join(base, "app")

	refused := map[string]string{
		"inside a synced folder":      filepath.Join(mine, "sub"),
		"holding a synced folder":     base,
		"the received folders' place": accept,
		"inside the received folders": filepath.Join(accept, "Docs"),
		"another room's folder":       other,
		"the app's data":              filepath.Join(appDir, "state"),
	}
	for what, path := range refused {
		if err := folderConflict(path, config, nil, appDir); err == nil {
			t.Errorf("%s (%s) was accepted", what, path)
		}
	}
	if err := folderConflict(free, config, nil, appDir); err != nil {
		t.Errorf("a free folder was refused: %v", err)
	}

	if runtime.GOOS == "windows" {
		link := filepath.Join(free, "alias")
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, mine).CombinedOutput(); err != nil {
			t.Fatalf("junction: %v %s", err, out)
		}
		if err := folderConflict(filepath.Join(link, "sub"), config, nil, appDir); err == nil {
			t.Error("a synced folder reached through a junction was accepted")
		}
	}
}

// Moving the received folders: each one goes (with its files and their
// times), the settings follow, and new ones go to the new place. Across
// drives too when this checkout is on another drive than the temp folder.
func TestSetAcceptRootMoves(t *testing.T) {
	places := map[string]string{"same drive": t.TempDir()}
	if here, err := os.MkdirTemp(".", "move-test-"); err == nil {
		defer os.RemoveAll(here)
		if absolute, err := filepath.Abs(here); err == nil && !SameDrive(absolute, places["same drive"]) {
			places["another drive"] = absolute
		}
	}
	for name, to := range places {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			old := filepath.Join(t.TempDir(), "Received")
			docs := filepath.Join(old, "Docs")
			if err := os.MkdirAll(filepath.Join(docs, "sub"), 0o755); err != nil {
				t.Fatal(err)
			}
			when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.Local)
			file := filepath.Join(docs, "sub", "a.txt")
			_ = os.WriteFile(file, []byte("hello"), 0o644)
			_ = os.Chtimes(file, when, when)

			runner, err := NewRunner(dir, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			if err := runner.Change(func(c *Config) error {
				c.AcceptRoot = old
				c.Folders = []engine.FolderConfig{{ID: "docs", Name: "Docs", Path: docs}}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(to, "New place")
			forgot := ""
			if err := runner.SetAcceptRoot(target, true, func(folder engine.FolderConfig) { forgot = folder.ID }); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(20 * time.Second)
			for runner.State().Moving == nil || runner.State().Moving.Active {
				if time.Now().After(deadline) {
					t.Fatal("the move did not finish")
				}
				time.Sleep(50 * time.Millisecond)
			}
			state := runner.State()
			if state.Moving.Error != nil || state.Moving.Done != 1 {
				t.Fatalf("move: %+v", state.Moving)
			}
			moved := filepath.Join(target, "Docs", "sub", "a.txt")
			if data, err := os.ReadFile(moved); err != nil || string(data) != "hello" {
				t.Fatalf("the file did not arrive: %q %v", data, err)
			}
			if info, _ := os.Stat(moved); !info.ModTime().Equal(when) {
				t.Fatalf("the file's time changed: %v", info.ModTime())
			}
			if _, err := os.Stat(docs); !os.IsNotExist(err) {
				t.Fatalf("the old folder is still there: %v", err)
			}
			config := runner.Config()
			if !samePath(config.AcceptRoot, target) || len(config.Folders) != 1 || !samePath(config.Folders[0].Path, filepath.Join(target, "Docs")) {
				t.Fatalf("settings after the move: %s %+v", config.AcceptRoot, config.Folders)
			}
			if forgot != "docs" {
				t.Fatal("the folder's File Explorer registration was not taken away first")
			}
			// A place inside a folder of one's own is refused.
			if err := runner.SetAcceptRoot(filepath.Join(target, "Docs", "sub"), false, nil); err == nil {
				t.Fatal("a place inside a synced folder was accepted")
			}
		})
	}
}
