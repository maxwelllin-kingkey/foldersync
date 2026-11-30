//go:build windows

package cloud

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A real sync root in a temporary folder: a local file turned into a synced
// placeholder, a placeholder for a file still to come, and in-sync toggled.
func TestSyncRootPlaceholders(t *testing.T) {
	if !Available() {
		t.Skip("no Cloud Files API on this Windows")
	}
	root := filepath.Join(t.TempDir(), "SyncRoot")
	_ = os.MkdirAll(root, 0o755)
	if err := Register(root, "FolderSyncTest", "0.1"); err != nil {
		t.Fatalf("register: %v", err)
	}
	defer func() {
		if err := Unregister(root); err != nil {
			t.Errorf("unregister: %v", err)
		}
	}()
	local := filepath.Join(root, "local.txt")
	_ = os.WriteFile(local, []byte("already here"), 0o644)
	if err := Convert(local, true); err != nil {
		t.Fatalf("convert: %v", err)
	}
	if state, err := StateOf(local); err != nil || !state.Placeholder || !state.InSync || state.Dehydrated {
		t.Fatalf("converted state %+v %v", state, err)
	}
	if err := CreatePlaceholder(root, "coming.bin", 1<<20, time.Now().Add(-time.Hour), []byte("coming")); err != nil {
		t.Fatalf("placeholder: %v", err)
	}
	coming := filepath.Join(root, "coming.bin")
	info, err := os.Stat(coming)
	if err != nil || info.Size() != 1<<20 {
		t.Fatalf("placeholder on disk %v %v", info, err)
	}
	if state, err := StateOf(coming); err != nil || !state.Placeholder || state.InSync || !state.Dehydrated {
		t.Fatalf("placeholder state %+v %v", state, err)
	}
	if err := SetInSync(local, false); err != nil {
		t.Fatalf("set not in sync: %v", err)
	}
	if state, _ := StateOf(local); state.InSync {
		t.Fatalf("still in sync %+v", state)
	}
	t.Logf("root %s", root)
}

// The engine's path for a file from another device: a placeholder while it
// downloads, then the real file moved over it and marked synced.
func TestPlaceholderReplacedByDownload(t *testing.T) {
	if !Available() {
		t.Skip("no Cloud Files API on this Windows")
	}
	root := filepath.Join(t.TempDir(), "SyncRoot")
	_ = os.MkdirAll(filepath.Join(root, "sub"), 0o755)
	if err := Register(root, "FolderSyncTest", "0.1"); err != nil {
		t.Fatalf("register: %v", err)
	}
	defer Unregister(root)
	if err := CreatePlaceholder(filepath.Join(root, "sub"), "photo.jpg", 5, time.Now(), []byte("photo")); err != nil {
		t.Fatalf("placeholder: %v", err)
	}
	target := filepath.Join(root, "sub", "photo.jpg")
	partial := target + ".dropsync-part"
	_ = os.WriteFile(partial, []byte("bytes"), 0o644)
	if err := os.Rename(partial, target); err != nil {
		t.Fatalf("moving the download over the placeholder: %v", err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "bytes" {
		t.Fatalf("content %q %v", data, err)
	}
	if err := Convert(target, true); err != nil {
		t.Fatalf("convert: %v", err)
	}
	if state, err := StateOf(target); err != nil || !state.Placeholder || !state.InSync || state.Dehydrated {
		t.Fatalf("state %+v %v", state, err)
	}
	// Edited afterwards: Windows clears in-sync by itself (the file shows as syncing).
	_ = os.WriteFile(target, []byte("edited"), 0o644)
	if state, _ := StateOf(target); state.InSync {
		t.Fatalf("an edit kept in-sync: %+v", state)
	}
}

// Marking a file synced or not must not touch its time or size: the scanner
// would take that for an edit, and the edit would mark it again, forever.
func TestStateChangesKeepTheFileTime(t *testing.T) {
	if !Available() {
		t.Skip("no Cloud Files API on this Windows")
	}
	root := filepath.Join(t.TempDir(), "SyncRoot")
	_ = os.MkdirAll(root, 0o755)
	if err := Register(root, "FolderSyncTest", "0.1"); err != nil {
		t.Fatalf("register: %v", err)
	}
	defer Unregister(root)
	file := filepath.Join(root, "doc.txt")
	_ = os.WriteFile(file, []byte("content"), 0o644)
	before, _ := os.Stat(file)
	if err := Convert(file, false); err != nil {
		t.Fatal(err)
	}
	if err := SetInSync(file, true); err != nil {
		t.Fatal(err)
	}
	if err := SetInSync(file, false); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(file)
	if !after.ModTime().Equal(before.ModTime()) || after.Size() != before.Size() {
		t.Fatalf("time %v -> %v, size %d -> %d", before.ModTime(), after.ModTime(), before.Size(), after.Size())
	}
}

// The engine's install, step by step, watching the file's time.
func TestInstallKeepsTheTime(t *testing.T) {
	if !Available() {
		t.Skip("no Cloud Files API on this Windows")
	}
	root := filepath.Join(t.TempDir(), "SyncRoot")
	_ = os.MkdirAll(root, 0o755)
	if err := Register(root, "FolderSyncTest", "0.1"); err != nil {
		t.Fatal(err)
	}
	defer Unregister(root)
	stamp := time.UnixMilli(1764400000123)
	_ = CreatePlaceholder(root, "a.txt", 15, stamp, []byte("a"))
	target := filepath.Join(root, "a.txt")
	partial := target + ".dropsync-part"
	_ = os.WriteFile(partial, []byte("from the laptop"), 0o644)
	if err := os.Rename(partial, target); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(target, stamp, stamp)
	first, _ := os.Stat(target)
	if err := Convert(target, true); err != nil {
		t.Fatal(err)
	}
	second, _ := os.Stat(target)
	t.Logf("after chtimes %v (%d), after convert %v (%d)", first.ModTime().UnixMilli(), first.Size(), second.ModTime().UnixMilli(), second.Size())
	if first.ModTime().UnixMilli() != second.ModTime().UnixMilli() || first.Size() != second.Size() {
		t.Fatal("converting changed the file")
	}
}

// Marked synced before it is moved in: the file at the final path is never
// caught half converted (a read there failed once, right after a download).
func TestConvertBeforeMovingIn(t *testing.T) {
	if !Available() {
		t.Skip("no Cloud Files API on this Windows")
	}
	root := filepath.Join(t.TempDir(), "SyncRoot")
	_ = os.MkdirAll(root, 0o755)
	if err := Register(root, "FolderSyncTest", "0.1"); err != nil {
		t.Fatal(err)
	}
	defer Unregister(root)
	_ = CreatePlaceholder(root, "a.txt", 5, time.Now(), []byte("a"))
	target := filepath.Join(root, "a.txt")
	partial := target + ".dropsync-part"
	_ = os.WriteFile(partial, []byte("bytes"), 0o644)
	if err := Convert(partial, false); err != nil {
		t.Fatalf("convert the download: %v", err)
	}
	if err := os.Rename(partial, target); err != nil {
		t.Fatalf("move in: %v", err)
	}
	// Moving it counts as a change; marking it synced again is light (no conversion).
	if err := SetInSync(target, true); err != nil {
		t.Fatalf("mark synced: %v", err)
	}
	state, err := StateOf(target)
	data, readErr := os.ReadFile(target)
	if err != nil || !state.Placeholder || !state.InSync || state.Dehydrated || readErr != nil || string(data) != "bytes" {
		t.Fatalf("state %+v %v, content %q %v", state, err, data, readErr)
	}
}
