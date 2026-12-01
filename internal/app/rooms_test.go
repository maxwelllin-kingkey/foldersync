package app

import (
	"testing"

	"streaming-cdn-sync/internal/engine"
)

// Switching rooms never takes one room's folders into another; back in a
// room, its folders return.
func TestSwitchRoomKeepsFoldersApart(t *testing.T) {
	c := &Config{Room: "roomaaaaaa", Folders: []engine.FolderConfig{{ID: "mine", Name: "Mine"}, {ID: "theirs", Name: "Shared by B"}}}
	c.SwitchRoom("roombbbbbb")
	if len(c.Folders) != 0 {
		t.Fatalf("the new room got the old room's folders: %+v", c.Folders)
	}
	c.Folders = append(c.Folders, engine.FolderConfig{ID: "other", Name: "Other"})
	c.SwitchRoom("roomaaaaaa")
	if len(c.Folders) != 2 || c.Folders[0].ID != "mine" || c.Folders[1].ID != "theirs" {
		t.Fatalf("back in the first room: %+v", c.Folders)
	}
	if got := c.RoomFolders["roombbbbbb"]; len(got) != 1 || got[0].ID != "other" {
		t.Fatalf("the second room's folders were not kept: %+v", c.RoomFolders)
	}
	c.SwitchRoom("")
	if c.Room != "" || len(c.Folders) != 0 || len(c.RoomFolders["roomaaaaaa"]) != 2 {
		t.Fatalf("leaving: room %q folders %+v kept %+v", c.Room, c.Folders, c.RoomFolders)
	}
	c.SwitchRoom("roomaaaaaa")
	if len(c.Folders) != 2 {
		t.Fatalf("rejoining: %+v", c.Folders)
	}
	copied := c.clone()
	copied.RoomFolders["roombbbbbb"][0].Name = "changed"
	if c.RoomFolders["roombbbbbb"][0].Name != "Other" {
		t.Fatal("clone shares the kept folders")
	}
}
