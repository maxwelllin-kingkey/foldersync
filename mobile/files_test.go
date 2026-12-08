package foldersync

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"streaming-cdn-sync/internal/app"
	"streaming-cdn-sync/internal/engine"
	"streaming-cdn-sync/internal/room"
	"streaming-cdn-sync/internal/testroom"
)

func readJSON[T any](t *testing.T, text string) T {
	t.Helper()
	var value T
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		t.Fatalf("%v: %s", err, text)
	}
	return value
}

func fileIs(path, want string) bool {
	data, err := os.ReadFile(path)
	return err == nil && string(data) == want
}

func gone(path string) bool {
	_, err := os.Stat(path)
	return os.IsNotExist(err)
}

// The phone keeps the files and folders it chose of a computer's folder,
// and only them, synced both ways; the photos stay one way (a photo deleted
// on the computer stays on the phone); a file left out leaves the phone but
// not the computer; and so does the whole folder.
func TestPhoneKeepsChosenFiles(t *testing.T) {
	server := testroom.Start()
	defer server.Close()
	code := app.NewRoomCode()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	received, work := t.TempDir(), t.TempDir()
	write := func(root, rel, text string) {
		full := filepath.Join(root, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(work, "a.txt", "a from the computer")
	write(work, "docs/b.txt", "b from the computer")
	write(work, "docs/c.txt", "c from the computer")
	write(work, "big/d.bin", "a big file the phone never wants")
	computer, err := engine.New(engine.Config{DeviceID: "desk", DeviceName: "Desktop", StateDir: t.TempDir(), AcceptRoot: received,
		Folders: []engine.FolderConfig{{ID: "folderWork01", Name: "Work", Path: work}}, Settle: 200 * time.Millisecond,
		Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	computer.Attach(room.New(room.Config{Origin: server.URL, Room: code, Name: "Desktop", Key: "desk-key-0123456789abcdef", Caps: engine.Caps()}, computer, nil))
	stopped := make(chan struct{})
	go func() { _ = computer.Run(ctx); close(stopped) }()
	t.Cleanup(func() { cancel(); <-stopped })

	data, files, photos := t.TempDir(), t.TempDir(), t.TempDir()
	if err := (&app.Config{Origin: server.URL, DeviceName: "Test phone", SendOnly: true}).Save(data); err != nil {
		t.Fatal(err)
	}
	write(photos, "Camera/IMG_1.jpg", "a photo")
	if err := Open(data, "", "0.1.0-dev"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeAll)
	if err := SetFilesRoot(files); err != nil {
		t.Fatal(err)
	}
	if err := Start(); err != nil {
		t.Fatal(err)
	}
	if err := Join(code); err != nil {
		t.Fatal(err)
	}
	folders, _ := json.Marshal([]photoFolder{{Name: "Test phone camera", Path: photos}})
	if err := SetPhotoFolders(string(folders)); err != nil {
		t.Fatal(err)
	}

	// The computer's folder is listed; the phone's own photos are not (they go one way).
	waitFor(t, "the computer's folder is listed", 30*time.Second, func() bool {
		list := readJSON[[]roomFolderView](t, RoomFolders())
		return len(list) == 1 && list[0].ID == "folderWork01" && list[0].Name == "Work" && !list[0].Held && len(list[0].Devices) == 1
	})
	waitFor(t, "the photo reaches the computer", 30*time.Second, func() bool {
		return fileIs(filepath.Join(received, "Test phone camera", "Camera", "IMG_1.jpg"), "a photo")
	})
	if list := readJSON[[]roomFolderView](t, RoomFolders()); len(list) != 1 {
		t.Fatalf("the phone's photos are listed among the room's folders: %+v", list)
	}

	var top browseView
	waitFor(t, "the folder's list comes", 30*time.Second, func() bool {
		top = readJSON[browseView](t, Browse("folderWork01", ""))
		return top.Ready && len(top.Items) == 3
	})
	if top.Items[0].Name != "big" || !top.Items[0].Dir || top.Items[1].Name != "docs" || top.Items[1].Files != 2 || top.Items[2].Name != "a.txt" || top.Items[2].Chosen != "none" {
		t.Fatalf("top %+v", top.Items)
	}

	// Chosen: a file, and a folder; on mobile data, what comes counts too.
	SetMetered(true)
	usedBefore := readState(t).MobileData.Used
	if err := Choose("folderWork01", "a.txt", false, true); err != nil {
		t.Fatal(err)
	}
	if err := Choose("folderWork01", "docs", true, true); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(files, "Work")
	waitFor(t, "the chosen files arrive", 30*time.Second, func() bool {
		return fileIs(filepath.Join(kept, "a.txt"), "a from the computer") &&
			fileIs(filepath.Join(kept, "docs", "b.txt"), "b from the computer") &&
			fileIs(filepath.Join(kept, "docs", "c.txt"), "c from the computer")
	})
	if !gone(filepath.Join(kept, "big")) {
		t.Fatal("a folder not chosen came to the phone")
	}
	if used := readState(t).MobileData.Used - usedBefore; used < int64(len("a from the computer")+len("b from the computer")+len("c from the computer")) {
		t.Fatalf("the files received over mobile data counted %d bytes", used)
	}
	SetMetered(false)
	top = readJSON[browseView](t, Browse("folderWork01", ""))
	if !top.Held || top.Whole || top.Items[0].Chosen != "none" || top.Items[1].Chosen != "all" || top.Items[2].Chosen != "all" || !top.Items[2].Here {
		t.Fatalf("after choosing %+v", top)
	}
	if state := readState(t); len(state.Files) != 1 || state.Files[0].Path != kept {
		t.Fatalf("state files %+v", state.Files)
	}

	// Both ways: an edit on the phone, a deletion on each side, a new file on the computer.
	write(kept, "docs/b.txt", "b edited on the phone")
	waitFor(t, "the phone's edit reaches the computer", 30*time.Second, func() bool {
		return fileIs(filepath.Join(work, "docs", "b.txt"), "b edited on the phone")
	})
	_ = os.Remove(filepath.Join(work, "a.txt"))
	waitFor(t, "the computer's deletion reaches the phone", 30*time.Second, func() bool { return gone(filepath.Join(kept, "a.txt")) })
	_ = os.Remove(filepath.Join(kept, "docs", "c.txt"))
	waitFor(t, "the phone's deletion reaches the computer", 30*time.Second, func() bool { return gone(filepath.Join(work, "docs", "c.txt")) })
	write(work, "docs/e.txt", "e new on the computer")
	write(work, "big/f.bin", "another big one")
	waitFor(t, "a new file in a chosen folder arrives", 30*time.Second, func() bool {
		return fileIs(filepath.Join(kept, "docs", "e.txt"), "e new on the computer")
	})

	// What is put in the phone's folder is synced too: a new file, a new
	// folder, a file renamed (gone under its old name on the computer).
	write(kept, "from the phone.txt", "made on the phone")
	write(kept, "phone made/x.txt", "x made on the phone")
	waitFor(t, "what was put on the phone reaches the computer", 30*time.Second, func() bool {
		State() // the app asks for it often; it is what notices new files
		return fileIs(filepath.Join(work, "from the phone.txt"), "made on the phone") &&
			fileIs(filepath.Join(work, "phone made", "x.txt"), "x made on the phone")
	})
	if err := os.Rename(filepath.Join(kept, "from the phone.txt"), filepath.Join(kept, "renamed on the phone.txt")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the rename reaches the computer", 30*time.Second, func() bool {
		State()
		return fileIs(filepath.Join(work, "renamed on the phone.txt"), "made on the phone") && gone(filepath.Join(work, "from the phone.txt"))
	})
	// The files gone (a.txt deleted on the computer, the old name) are chosen no longer.
	waitFor(t, "the gone files leave the choice", 10*time.Second, func() bool {
		State()
		list := readJSON[[]roomFolderView](t, RoomFolders())
		return len(list) == 1 && list[0].Chosen == 3 // docs/, phone made/, renamed on the phone.txt
	})
	if !gone(filepath.Join(kept, "big")) {
		t.Fatal("a folder not chosen came to the phone")
	}

	// The photos stay one way: deleted on the computer, kept on the phone.
	_ = os.Remove(filepath.Join(received, "Test phone camera", "Camera", "IMG_1.jpg"))
	time.Sleep(2 * time.Second)
	if !fileIs(filepath.Join(photos, "Camera", "IMG_1.jpg"), "a photo") {
		t.Fatal("a photo deleted on the computer left the phone")
	}

	// A file of a chosen folder left out: it leaves the phone, not the computer.
	if err := Choose("folderWork01", "docs/b.txt", false, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the file left out leaves the phone", 10*time.Second, func() bool { return gone(filepath.Join(kept, "docs", "b.txt")) })
	docs := readJSON[browseView](t, Browse("folderWork01", "docs"))
	if len(docs.Items) != 2 || docs.Items[0].Name != "b.txt" || docs.Items[0].Chosen != "none" || docs.Items[1].Chosen != "all" {
		t.Fatalf("docs %+v", docs.Items)
	}
	time.Sleep(2 * time.Second)
	if !fileIs(filepath.Join(work, "docs", "b.txt"), "b edited on the phone") || !fileIs(filepath.Join(kept, "docs", "e.txt"), "e new on the computer") {
		t.Fatal("leaving a file out changed the computer's copy, or the rest of the folder")
	}
	if !gone(filepath.Join(kept, "big")) {
		t.Fatal("a folder not chosen came to the phone")
	}

	// The whole folder left out: the phone keeps nothing of it, the computer all.
	if err := Choose("folderWork01", "", true, false); err != nil {
		t.Fatal(err)
	}
	if !gone(kept) {
		entries, _ := os.ReadDir(kept)
		t.Fatalf("the folder is still on the phone: %v", entries)
	}
	if state := readState(t); len(state.Files) != 0 {
		t.Fatalf("still kept %+v", state.Files)
	}
	waitFor(t, "connected again", 30*time.Second, func() bool { return len(readState(t).Connected) == 1 })
	time.Sleep(2 * time.Second)
	for _, rel := range []string{"docs/b.txt", "docs/e.txt", "big/d.bin", "big/f.bin"} {
		if gone(filepath.Join(work, filepath.FromSlash(rel))) {
			t.Fatalf("%s left the computer", rel)
		}
	}

	// The phone's folder deleted outright (in the Files app): the computer
	// keeps every file, and the phone no longer keeps the folder.
	if err := Choose("folderWork01", "big", true, true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the chosen folder arrives", 30*time.Second, func() bool {
		return fileIs(filepath.Join(kept, "big", "d.bin"), "a big file the phone never wants")
	})
	if err := os.RemoveAll(kept); err != nil {
		t.Fatal(err)
	}
	write(work, "big/g.bin", "new while the phone's folder is gone")
	time.Sleep(3 * time.Second)
	for _, rel := range []string{"big/d.bin", "big/f.bin", "docs/b.txt"} {
		if gone(filepath.Join(work, filepath.FromSlash(rel))) {
			t.Fatalf("%s left the computer when the phone's folder was deleted", rel)
		}
	}
	if !gone(kept) {
		t.Fatal("the deleted folder was made again")
	}
	Stop()
	if err := Start(); err != nil {
		t.Fatal(err)
	}
	if state := readState(t); len(state.Files) != 0 {
		t.Fatalf("a deleted folder is still kept: %+v", state.Files)
	}
}
