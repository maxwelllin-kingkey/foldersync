package foldersync

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestPhoneInAWebRoom is a phone, run by hand against a real website: it
// joins the room FOLDERSYNC_WEB_ROOM (made in the web version, which keeps a
// copy of every file) and backs up the pictures in ios/e2e/photos for
// FOLDERSYNC_WEB_MINUTES (default 3), so a person can watch them arrive on
// the web page: what an App Store reviewer, who has no FolderSync computer,
// is asked to do.
//
//	FOLDERSYNC_WEB_ROOM=<code> go test ./mobile -run TestPhoneInAWebRoom -v
func TestPhoneInAWebRoom(t *testing.T) {
	room := os.Getenv("FOLDERSYNC_WEB_ROOM")
	if room == "" {
		t.Skip("a hand-run test: FOLDERSYNC_WEB_ROOM=<a room made in the web version>")
	}
	minutes := 3
	if value := os.Getenv("FOLDERSYNC_WEB_MINUTES"); value != "" {
		if _, err := fmt.Sscan(value, &minutes); err != nil {
			t.Fatal(err)
		}
	}
	data := t.TempDir()
	photos := filepath.Join(t.TempDir(), "Camera")
	if err := os.MkdirAll(photos, 0o755); err != nil {
		t.Fatal(err)
	}
	sources, _ := filepath.Glob(filepath.Join("ios", "e2e", "photos", "*"))
	if len(sources) == 0 {
		t.Fatal("no pictures in ios/e2e/photos")
	}
	for _, source := range sources {
		copyTestFile(t, source, filepath.Join(photos, filepath.Base(source)))
	}
	t.Cleanup(closeAll)
	if err := Open(data, "Test iPhone", "0.0.1"); err != nil {
		t.Fatal(err)
	}
	if origin := os.Getenv("FOLDERSYNC_WEB_ORIGIN"); origin != "" {
		if err := SetServer(origin); err != nil {
			t.Fatal(err)
		}
	}
	if err := Join(room); err != nil {
		t.Fatal(err)
	}
	folders, _ := json.Marshal([]map[string]string{{"name": "iPhone photos", "path": photos}})
	if err := SetPhotoFolders(string(folders)); err != nil {
		t.Fatal(err)
	}
	SetPhotosComplete(true)
	if err := Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Duration(minutes) * time.Minute)
	for time.Now().Before(deadline) {
		time.Sleep(10 * time.Second)
		t.Logf("state: %s", State())
	}
	t.Logf("delivered: %s", Delivered())
}

func copyTestFile(t *testing.T, source, target string) {
	t.Helper()
	in, err := os.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(target)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
}
