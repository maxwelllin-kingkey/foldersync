package foldersync

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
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

func jpegOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{uint8(x), uint8(y), 120, 255})
		}
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, nil); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func itemNamed(items []listItem, name string) (listItem, bool) {
	for _, item := range items {
		if item.Name == name {
			return item, true
		}
	}
	return listItem{}, false
}

// The file browser: the computer's folder on the first screen, its files
// listed with thumbnails, a file opened without being kept, a file added
// from the phone reaching the computer (and then leaving the phone), a
// folder kept and a file of it deleted, the inbox, and the lists still
// there once the computer is off.
func TestFileBrowser(t *testing.T) {
	server := testroom.Start()
	defer server.Close()
	code := app.NewRoomCode()

	computerCtx, stopComputer := context.WithCancel(context.Background())
	defer stopComputer()
	work := t.TempDir()
	write := func(root, rel string, data []byte) {
		full := filepath.Join(root, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(work, "a.txt", []byte("a from the computer"))
	write(work, "docs/b.txt", []byte("b from the computer"))
	write(work, "beach.jpg", jpegOf(t, 900, 600))
	computer, err := engine.New(engine.Config{DeviceID: "desk", DeviceName: "Desktop", StateDir: t.TempDir(), AcceptRoot: t.TempDir(),
		Folders: []engine.FolderConfig{{ID: "folderWork01", Name: "Work", Path: work}}, Settle: 200 * time.Millisecond,
		Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	computer.Attach(room.New(room.Config{Origin: server.URL, Room: code, Name: "Desktop", Key: "desk-key-0123456789abcdef", Caps: engine.Caps()}, computer, nil))
	stopped := make(chan struct{})
	go func() { _ = computer.Run(computerCtx); close(stopped) }()
	t.Cleanup(func() { stopComputer(); <-stopped })

	data, files := t.TempDir(), t.TempDir()
	if err := (&app.Config{Origin: server.URL, DeviceName: "Test phone", SendOnly: true}).Save(data); err != nil {
		t.Fatal(err)
	}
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

	waitFor(t, "the computer's folder is on the first screen", 30*time.Second, func() bool {
		home := readJSON[homeView](t, Home())
		return len(home.Computers) == 1 && home.Computers[0] == "Desktop" && len(home.Folders) == 1 &&
			home.Folders[0].ID == "folderWork01" && home.Folders[0].Online && home.Folders[0].Kept == "none" && home.Folders[0].Kind == "computer"
	})
	var top listView
	waitFor(t, "the folder lists its files and a thumbnail", 30*time.Second, func() bool {
		top = readJSON[listView](t, List("folderWork01", ""))
		beach, _ := itemNamed(top.Items, "beach.jpg")
		return top.Known && top.Online && len(top.Items) == 3 && top.Items[0].Name == "docs" && top.Items[0].Dir && beach.Thumb != ""
	})
	beach, _ := itemNamed(top.Items, "beach.jpg")
	if thumb, err := os.ReadFile(beach.Thumb); err != nil || !bytes.HasPrefix(thumb, []byte{0xFF, 0xD8}) {
		t.Fatalf("the thumbnail is not a JPEG: %v", err)
	}

	// Opened without being kept: it comes into the cache, and the phone keeps nothing.
	var opened fetchView
	waitFor(t, "a.txt opens", 30*time.Second, func() bool {
		opened = readJSON[fetchView](t, Fetch("folderWork01", "a.txt"))
		if opened.Error != "" {
			t.Fatal(opened.Error)
		}
		return opened.Local != ""
	})
	if !fileIs(opened.Local, "a from the computer") || filepath.Dir(opened.Local) == files {
		t.Fatalf("opened %q", opened.Local)
	}
	waitFor(t, "the opened file is no longer kept", 20*time.Second, func() bool {
		_, held := heldFolder(currentConfig(t).Folders, "folderWork01")
		work, _ := idleFolder(currentConfig(t).Folders, "folderWork01")
		entries, _ := os.ReadDir(work.Path)
		return !held && work.Path != "" && len(entries) <= 1 // (the trash, hidden)
	})
	if home := readJSON[homeView](t, Home()); !home.Folders[0].Online || home.Folders[0].Kept != "none" {
		t.Fatalf("the sync restarted, or the folder shows as kept: %+v", home.Folders)
	}
	if item, _ := itemNamed(readJSON[listView](t, List("folderWork01", "")).Items, "a.txt"); item.Local != opened.Local || item.Kept != "none" {
		t.Fatalf("a.txt listed %+v", item)
	}

	// Added from the phone into a folder it does not keep: it reaches the computer, then leaves the phone.
	place, err := Place("folderWork01", "docs", "new.txt")
	if err != nil {
		t.Fatal(err)
	}
	write(filepath.Dir(place), filepath.Base(place), []byte("added on the phone"))
	waitFor(t, "the added file reaches the computer", 30*time.Second, func() bool {
		return fileIs(filepath.Join(work, "docs", "new.txt"), "added on the phone")
	})
	waitFor(t, "the added file leaves the phone", 30*time.Second, func() bool {
		Home() // (the app keeps asking; the phone's copy goes on one of the calls)
		_, held := heldFolder(currentConfig(t).Folders, "folderWork01")
		return !held && gone(place)
	})
	if !fileIs(filepath.Join(work, "docs", "new.txt"), "added on the phone") {
		t.Fatal("the computer lost the added file")
	}
	if again, _ := Place("folderWork01", "docs", "new.txt"); filepath.Base(again) != "new (2).txt" {
		t.Fatalf("a taken name was given again: %s", again)
	}
	_ = Keep("folderWork01", "docs/new (2).txt", false, false)

	// A folder kept: its files come and stay; one deleted on the phone goes from the computer.
	if err := Keep("folderWork01", "docs", true, true); err != nil {
		t.Fatal(err)
	}
	var docs listView
	waitFor(t, "the kept folder's files come", 30*time.Second, func() bool {
		docs = readJSON[listView](t, List("folderWork01", "docs"))
		b, _ := itemNamed(docs.Items, "b.txt")
		return docs.Kept == "all" && b.Local != "" && fileIs(b.Local, "b from the computer")
	})
	if err := Delete("folderWork01", "docs/b.txt"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the deletion reaches the computer", 30*time.Second, func() bool {
		return gone(filepath.Join(work, "docs", "b.txt"))
	})
	if err := Delete("folderWork01", "a.txt"); err == nil {
		t.Fatal("deleted a file the phone does not keep")
	}

	// The inbox: what the phone adds there is listed, and reaches the computer.
	inbox, err := Inbox("From the phone")
	if err != nil {
		t.Fatal(err)
	}
	inboxID := inboxID(currentConfig(t).DeviceID)
	place, err = Place(inboxID, "", "note.txt")
	if err != nil || filepath.Dir(place) != inbox {
		t.Fatalf("inbox place %q: %v", place, err)
	}
	write(inbox, "note.txt", []byte("a note"))
	waitFor(t, "the inbox file is with the computer", 30*time.Second, func() bool {
		list := readJSON[listView](t, List(inboxID, ""))
		note, ok := itemNamed(list.Items, "note.txt")
		return ok && note.Local == place && !note.Uploading
	})
	home := readJSON[homeView](t, Home())
	if last := home.Folders[len(home.Folders)-1]; last.ID != inboxID || last.Kind != "phone" || last.Name != "From the phone" {
		t.Fatalf("the inbox on the first screen: %+v", home.Folders)
	}

	// The computer off: the folder and its files are still listed, as last seen.
	stopComputer()
	<-stopped
	waitFor(t, "the computer is gone", 30*time.Second, func() bool {
		home := readJSON[homeView](t, Home())
		return len(home.Computers) == 0 && len(home.Folders) == 2 && !home.Folders[0].Online
	})
	offline := readJSON[listView](t, List("folderWork01", ""))
	if !offline.Known || offline.Online || len(offline.Items) != 3 {
		t.Fatalf("the list once the computer is off: %+v", offline)
	}
	if item, _ := itemNamed(offline.Items, "a.txt"); item.Local == "" {
		t.Fatal("the file opened before is not there to open")
	}
	if fetched := readJSON[fetchView](t, Fetch("folderWork01", "a.txt")); fetched.Local == "" {
		t.Fatalf("a file opened before does not open: %+v", fetched)
	}
	if fetched := readJSON[fetchView](t, Fetch("folderWork01", "beach.jpg")); fetched.Error == "" {
		t.Fatalf("a file never opened opens with the computer off: %+v", fetched)
	}
}

func currentConfig(t *testing.T) app.Config {
	t.Helper()
	r, err := current()
	if err != nil {
		t.Fatal(err)
	}
	return r.Config()
}
