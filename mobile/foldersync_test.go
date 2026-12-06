package foldersync

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"streaming-cdn-sync/internal/app"
	"streaming-cdn-sync/internal/engine"
	"streaming-cdn-sync/internal/room"
	"streaming-cdn-sync/internal/testroom"
)

func readState(t *testing.T) phoneState {
	t.Helper()
	var state phoneState
	if err := json.Unmarshal([]byte(State()), &state); err != nil {
		t.Fatal(err)
	}
	return state
}

func waitFor(t *testing.T, what string, within time.Duration, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("timed out: %s (state %s)", what, State())
}

// The phone joins a computer's room by its link, backs up its photos, counts
// them as backed up once the computer has them (also after a restart), and
// takes in none of the computer's folders.
func TestPhoneBacksUpPhotos(t *testing.T) {
	server := testroom.Start()
	defer server.Close()
	code := app.NewRoomCode()

	// The computer.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	received, own := t.TempDir(), t.TempDir()
	_ = os.WriteFile(filepath.Join(own, "work.txt"), []byte("the computer's own"), 0o644)
	computer, err := engine.New(engine.Config{DeviceID: "desk", DeviceName: "Desktop", StateDir: t.TempDir(), AcceptRoot: received,
		Folders: []engine.FolderConfig{{ID: "folderWork01", Name: "Work", Path: own}}, Settle: 200 * time.Millisecond,
		Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	computer.Attach(room.New(room.Config{Origin: server.URL, Room: code, Name: "Desktop", Key: "desk-key-0123456789abcdef", Caps: engine.Caps()}, computer, nil))
	stopped := make(chan struct{})
	go func() { _ = computer.Run(ctx); close(stopped) }()
	t.Cleanup(func() { cancel(); <-stopped })

	// The phone.
	data := t.TempDir()
	if err := (&app.Config{Origin: server.URL, DeviceName: "Test phone", SendOnly: true}).Save(data); err != nil {
		t.Fatal(err)
	}
	photos := t.TempDir()
	_ = os.MkdirAll(filepath.Join(photos, "Camera"), 0o755)
	_ = os.WriteFile(filepath.Join(photos, "Camera", "IMG_1.jpg"), []byte("first photo"), 0o644)
	_ = os.WriteFile(filepath.Join(photos, "Camera", "IMG_2.jpg"), []byte("second photo"), 0o644)
	if err := Open(data, "ignored, the settings exist", "0.1.0-dev"); err != nil {
		t.Fatal(err)
	}
	if err := Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeAll)
	if err := Join("https://example.test/foldersync/s/" + code); err == nil {
		t.Fatal("a share link was taken as a room")
	}
	if err := Join("https://example.test/foldersync/" + code); err != nil {
		t.Fatal(err)
	}
	folders, _ := json.Marshal([]photoFolder{{Name: "Test phone camera", Path: photos}})
	if err := SetPhotoFolders(string(folders)); err != nil {
		t.Fatal(err)
	}

	copyDir := filepath.Join(received, "Test phone camera", "Camera")
	waitFor(t, "the photos are backed up", 60*time.Second, func() bool {
		progress := readState(t).Photos.Progress
		return progress.Files == 2 && progress.Backed == 2 && progress.Pending == 0
	})
	for _, name := range []string{"IMG_1.jpg", "IMG_2.jpg"} {
		if data, err := os.ReadFile(filepath.Join(copyDir, name)); err != nil || len(data) == 0 {
			t.Fatalf("%s is not on the computer: %v", name, err)
		}
	}
	if state := readState(t); state.Room != code || len(state.Connected) != 1 || state.Connected[0] != "Desktop" || state.Device != "Test phone" {
		t.Fatalf("state %+v", state)
	}

	// A new photo is pending, then backed up; on mobile data, it counts.
	SetMetered(true)
	_ = os.WriteFile(filepath.Join(photos, "Camera", "IMG_3.jpg"), []byte("third photo"), 0o644)
	waitFor(t, "the new photo is backed up", 30*time.Second, func() bool {
		progress := readState(t).Photos.Progress
		return progress.Files == 3 && progress.Backed == 3
	})
	if state := readState(t); state.Served == 0 || state.MobileData.Used < int64(len("third photo")) {
		t.Fatalf("sent %d pieces, %d bytes on mobile data", state.Served, state.MobileData.Used)
	}
	SetMetered(false)
	if delivered := Delivered(); delivered == "[]" {
		t.Fatal("nothing was listed as delivered")
	}

	// Stopped and started again (the next background run): still backed up.
	Stop()
	if readState(t).Running {
		t.Fatal("still running after Stop")
	}
	if err := Start(); err != nil {
		t.Fatal(err)
	}
	if progress := readState(t).Photos.Progress; progress.Backed != 3 {
		t.Fatalf("after a restart: %+v", progress)
	}

	// A photo out of sight (access to some photos only) is not forgotten...
	first, away := filepath.Join(photos, "Camera", "IMG_1.jpg"), filepath.Join(t.TempDir(), "IMG_1.jpg")
	if err := os.Rename(first, away); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the photo is out of sight", 10*time.Second, func() bool { return readState(t).Photos.Progress.Files == 2 })
	_ = os.Rename(away, first)
	waitFor(t, "the photo is backed up still", 10*time.Second, func() bool {
		progress := readState(t).Photos.Progress
		return progress.Files == 3 && progress.Backed == 3
	})
	// ...but one deleted while the folders show every photo is.
	SetPhotosComplete(true)
	_ = os.Rename(first, away)
	waitFor(t, "the photo is deleted", 10*time.Second, func() bool { return readState(t).Photos.Progress.Files == 2 })
	_ = os.Rename(away, first)
	waitFor(t, "the photo is new again", 10*time.Second, func() bool {
		progress := readState(t).Photos.Progress
		return progress.Files == 3 && progress.Backed == 2
	})
	// The computer has it already, so nothing moves: the phone asks the
	// computer for its whole list again, and counts the photo backed up.
	stuckAfter, recheckEvery = time.Second, 0
	t.Cleanup(func() { stuckAfter, recheckEvery = time.Minute, 6*time.Hour })
	waitFor(t, "the phone counts again", 20*time.Second, func() bool {
		progress := readState(t).Photos.Progress
		return progress.Files == 3 && progress.Backed == 3
	})

	// A folder no longer backed up (Pictures turned off) keeps its count for when it is again.
	if err := SetPhotoFolders("[]"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "no folders", 10*time.Second, func() bool { return readState(t).Photos.Progress.Files == 0 })
	if err := SetPhotoFolders(string(folders)); err != nil {
		t.Fatal(err)
	}
	if progress := readState(t).Photos.Progress; progress.Backed != 3 {
		t.Fatalf("the folder back: %+v", progress)
	}

	// The computer's own folder never came to the phone.
	if entries, _ := os.ReadDir(data); containsName(entries, "Work") {
		t.Fatal("the computer's folder was copied to the phone")
	}
}

func containsName(entries []os.DirEntry, name string) bool {
	for _, entry := range entries {
		if entry.Name() == name {
			return true
		}
	}
	return false
}

// A folder with a key stays the same folder when its path changes (an iOS
// app's folders move when it is updated); without one, the path names it.
func TestPhotoFolderKeyOutlivesItsPath(t *testing.T) {
	if err := Open(t.TempDir(), "Test phone", "0.1.0-dev"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeAll)
	id := func(folder photoFolder) string {
		t.Helper()
		folders, _ := json.Marshal([]photoFolder{folder})
		if err := SetPhotoFolders(string(folders)); err != nil {
			t.Fatal(err)
		}
		return sendFolders(runner.Config().Folders)[0].ID
	}
	first, second := t.TempDir(), t.TempDir()
	keyed := id(photoFolder{Name: "Test phone photos", Path: first, Key: "photos"})
	if moved := id(photoFolder{Name: "Test phone photos", Path: second, Key: "photos"}); moved != keyed {
		t.Fatalf("the folder changed with its path: %s, %s", keyed, moved)
	}
	if byPath := id(photoFolder{Name: "Test phone photos", Path: first}); byPath == keyed {
		t.Fatal("a folder without a key is named by its key")
	}
	if got := sendFolders(runner.Config().Folders); len(got) != 1 || got[0].Path != filepath.Clean(first) {
		t.Fatalf("folders %+v", got)
	}

	for origin, ok := range map[string]bool{"https://sync.example.test": true, "http://127.0.0.1:8080": true,
		"http://example.test": false, "https://sync.example.test/path": false, "ftp://127.0.0.1": false} {
		if err := SetServer(origin); (err == nil) != ok {
			t.Errorf("SetServer(%q): %v", origin, err)
		}
	}
	_ = SetServer("http://127.0.0.1:8080/")
	if got := runner.Config().Origin; got != "http://127.0.0.1:8080" {
		t.Errorf("origin %q", got)
	}
}

// The Android app from the website learns of a newer version there.
func TestNewerVersionOnTheWebsite(t *testing.T) {
	var offered atomic.Value
	offered.Store("0.8.0")
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/downloads/foldersync-manifest-android.json" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"version":%q,"file":"FolderSync.apk","size":1,"sha256":%q}`, offered.Load(), strings.Repeat("0", 64))
	}))
	defer site.Close()
	if err := Open(t.TempDir(), "Test phone", "0.7.1"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeAll)
	if err := SetServer(site.URL); err != nil {
		t.Fatal(err)
	}
	if got := NewerVersion("foldersync-manifest-android.json"); got != "0.8.0" {
		t.Fatalf("newer version %q, want 0.8.0", got)
	}
	offered.Store("0.7.1")
	if got := NewerVersion("foldersync-manifest-android.json"); got != "" {
		t.Fatalf("the same version is offered as newer: %q", got)
	}
	if got := NewerVersion("missing.json"); got != "" {
		t.Fatalf("a missing list gives %q", got)
	}
}
