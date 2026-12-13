package foldersync

import (
	"os"
	"path/filepath"
	"testing"

	"streaming-cdn-sync/internal/app"
)

// Files other apps share go to the inbox: a folder of the files root, made
// once, that the room's computers receive and that follows the phone from
// room to room; a name already there gets a number.
func TestInboxFollowsThePhone(t *testing.T) {
	data, files := t.TempDir(), t.TempDir()
	if err := (&app.Config{Origin: "http://127.0.0.1:9", DeviceName: "Test phone", SendOnly: true}).Save(data); err != nil {
		t.Fatal(err)
	}
	if err := Open(data, "", "0.1.0-dev"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeAll)
	if err := SetFilesRoot(files); err != nil {
		t.Fatal(err)
	}
	first, second := app.NewRoomCode(), app.NewRoomCode()
	if err := Join(first); err != nil {
		t.Fatal(err)
	}
	inbox, err := Inbox("收到的檔案")
	if err != nil {
		t.Fatal(err)
	}
	if inbox != filepath.Join(files, "收到的檔案") {
		t.Fatalf("inbox at %s", inbox)
	}
	if again, _ := Inbox("Received"); again != inbox {
		t.Fatalf("a second inbox: %s", again)
	}
	place := InboxPlace(inbox, "report.pdf")
	if err := os.WriteFile(place, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if next := InboxPlace(inbox, "report.pdf"); next != filepath.Join(inbox, "report (2).pdf") {
		t.Fatalf("next place %s", next)
	}
	if odd := InboxPlace(inbox, `..\a:b.txt`); filepath.Dir(odd) != inbox {
		t.Fatalf("a name left the inbox: %s", odd)
	}

	has := func() int {
		n := 0
		for _, folder := range current_(t).Folders {
			if folder.ID == inboxID(current_(t).DeviceID) {
				n++
			}
		}
		return n
	}
	for _, room := range []string{second, first, ""} {
		if room == "" {
			if err := Leave(); err != nil {
				t.Fatal(err)
			}
		} else if err := Join(room); err != nil {
			t.Fatal(err)
		}
		if n := has(); n != 1 {
			t.Fatalf("in room %q the inbox is there %d times", room, n)
		}
	}
	if list := readJSON[[]roomFolderView](t, RoomFolders()); len(list) != 0 {
		t.Fatalf("the inbox is listed with the room's folders: %+v", list)
	}
}

func current_(t *testing.T) app.Config {
	t.Helper()
	r, err := current()
	if err != nil {
		t.Fatal(err)
	}
	return r.Config()
}
