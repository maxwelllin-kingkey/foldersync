package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"streaming-cdn-sync/internal/testroom"
)

// A phone backs up its photos: its send-only folder arrives on the computer;
// a photo removed on the phone (to free space) stays on the computer; a
// change made on the computer does not come back to the phone; and the phone
// takes in none of the computer's own folders.
func TestSendOnlyFolder(t *testing.T) {
	server := testroom.Start()
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	photos := t.TempDir()
	_ = os.MkdirAll(filepath.Join(photos, "Camera"), 0o755)
	_ = os.WriteFile(filepath.Join(photos, "Camera", "IMG_1.jpg"), []byte("first photo"), 0o644)
	_ = os.WriteFile(filepath.Join(photos, "Camera", "IMG_2.jpg"), []byte("second photo"), 0o644)
	computerOwn := t.TempDir()
	_ = os.WriteFile(filepath.Join(computerOwn, "work.txt"), []byte("not for the phone"), 0o644)

	startDevice(t, ctx, server.URL, "phone", "Phone", []FolderConfig{{ID: "photosPhone1", Name: "Phone photos", Path: photos, Access: AccessSend}}, "")
	time.Sleep(300 * time.Millisecond)
	received := t.TempDir()
	computer := startDevice(t, ctx, server.URL, "desk", "Desktop", []FolderConfig{{ID: "folderWork01", Name: "Work", Path: computerOwn}}, received)
	copyDir := filepath.Join(received, "Phone photos")

	eventually(t, "the photos arrive on the computer", 30*time.Second, func() bool {
		return sameFile(filepath.Join(photos, "Camera", "IMG_1.jpg"), filepath.Join(copyDir, "Camera", "IMG_1.jpg")) &&
			sameFile(filepath.Join(photos, "Camera", "IMG_2.jpg"), filepath.Join(copyDir, "Camera", "IMG_2.jpg"))
	})

	// Freed on the phone: kept on the computer. A new photo still goes.
	_ = os.Remove(filepath.Join(photos, "Camera", "IMG_1.jpg"))
	_ = os.WriteFile(filepath.Join(photos, "Camera", "IMG_3.jpg"), []byte("third photo"), 0o644)
	eventually(t, "a new photo arrives", 20*time.Second, func() bool {
		return sameFile(filepath.Join(photos, "Camera", "IMG_3.jpg"), filepath.Join(copyDir, "Camera", "IMG_3.jpg"))
	})
	time.Sleep(2 * time.Second)
	if data, err := os.ReadFile(filepath.Join(copyDir, "Camera", "IMG_1.jpg")); err != nil || string(data) != "first photo" {
		t.Fatalf("a photo removed on the phone left the computer: %q %v", data, err)
	}

	// Changed or removed on the computer: the phone keeps its own.
	_ = os.WriteFile(filepath.Join(copyDir, "Camera", "IMG_2.jpg"), []byte("edited on the computer"), 0o644)
	_ = os.Remove(filepath.Join(copyDir, "Camera", "IMG_3.jpg"))
	time.Sleep(3 * time.Second)
	if data, _ := os.ReadFile(filepath.Join(photos, "Camera", "IMG_2.jpg")); string(data) != "second photo" {
		t.Fatalf("a change on the computer reached the phone: %q", data)
	}
	if _, err := os.Stat(filepath.Join(photos, "Camera", "IMG_3.jpg")); err != nil {
		t.Fatalf("a removal on the computer reached the phone: %v", err)
	}

	// The computer's own folder never came to the phone.
	for _, folder := range computer.engine.Folders() {
		if folder.ID == "photosPhone1" && folder.Access != "" {
			t.Fatalf("the computer keeps the phone's folder as %q", folder.Access)
		}
	}
	if entries, _ := os.ReadDir(photos); len(entries) != 1 {
		t.Fatalf("the phone's folder has %d entries", len(entries))
	}
}
