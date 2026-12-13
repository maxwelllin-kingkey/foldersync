//go:build windows

package explorer

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"

	"streaming-cdn-sync/internal/cloud"
	"streaming-cdn-sync/internal/engine"
	"streaming-cdn-sync/internal/room"
	"streaming-cdn-sync/internal/testroom"
)

func start(t *testing.T, ctx context.Context, origin, id string, folders []engine.FolderConfig, accept string, shell engine.Shell) {
	t.Helper()
	sync, err := engine.New(engine.Config{
		DeviceID: id, DeviceName: id, StateDir: t.TempDir(), Folders: folders, AcceptRoot: accept,
		Settle: 200 * time.Millisecond, Shell: shell, Logger: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level()})).With("device", id),
	})
	if err != nil {
		t.Fatal(err)
	}
	member := room.New(room.Config{Origin: origin, Room: "testroom01", Name: id, Key: id + "-key-0123456789", Caps: engine.Caps(),
		ICEServers: []webrtc.ICEServer{}, NoRelay: true, LoopbackOnly: true}, sync, nil)
	sync.Attach(member)
	// Stopped before the test's folders are removed (cleanups run last first).
	stopped := make(chan struct{})
	go func() { _ = sync.Run(ctx); close(stopped) }()
	t.Cleanup(func() {
		select {
		case <-stopped:
		case <-time.After(10 * time.Second):
			t.Error("the device did not stop")
		}
	})
}

func eventually(t *testing.T, what string, check func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if check() {
			return
		}
	}
	t.Fatalf("timed out: %s", what)
}

// A file from another device lands as a synced placeholder; an edit here
// shows as syncing until the other device has it, then synced again.
func TestSyncStateShownInExplorer(t *testing.T) {
	if !Available() {
		t.Skip("no Cloud Files API on this Windows")
	}
	server := testroom.Start()
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	shared := t.TempDir()
	_ = os.WriteFile(filepath.Join(shared, "a.txt"), []byte("from the laptop"), 0o644)
	start(t, ctx, server.URL, "laptop", []engine.FolderConfig{{ID: "folderDocs01", Name: "Docs", Path: shared}}, "", nil)
	time.Sleep(300 * time.Millisecond)
	accept := syncDir(t)
	shell := &Explorer{Provider: "FolderSyncTest", Version: "0.1", LowLevel: true, Logger: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level()}))}
	shell.SetReceived(accept) // as the app's runner does
	start(t, ctx, server.URL, "desk", nil, accept, shell)
	local := filepath.Join(accept, "Docs", "a.txt")
	defer cloud.Unregister(accept)

	eventually(t, "the file arrives synced", func() bool {
		state, err := cloud.StateOf(local)
		data, readErr := os.ReadFile(local)
		if os.Getenv("SYNC_TEST_LOG") != "" {
			t.Logf("state %+v %v content %q %v", state, err, data, readErr)
		}
		return err == nil && state.Placeholder && state.InSync && string(data) == "from the laptop"
	})
	_ = os.WriteFile(local, []byte("edited on the desk"), 0o644)
	eventually(t, "the edit shows as syncing", func() bool {
		state, _ := cloud.StateOf(local)
		return !state.InSync
	})
	eventually(t, "the laptop has the edit", func() bool {
		data, _ := os.ReadFile(filepath.Join(shared, "a.txt"))
		return string(data) == "edited on the desk"
	})
	eventually(t, "the edit shows as synced once the laptop has it", func() bool {
		state, _ := cloud.StateOf(local)
		return state.InSync
	})
}

// The folders other devices share are one sync root (one navigation pane
// entry), their place: a folder's own sync root from before goes, a folder
// chosen elsewhere keeps its own, and the place can be let go again.
func TestReceivedFoldersAreOneEntry(t *testing.T) {
	if !Available() {
		t.Skip("no Cloud Files API on this Windows")
	}
	accept := filepath.Join(syncDir(t), "received")
	docs := engine.FolderConfig{ID: "folderDocs01", Name: "Docs", Path: filepath.Join(accept, "Docs")}
	music := engine.FolderConfig{ID: "folderMusic1", Name: "Music", Path: filepath.Join(accept, "Music")}
	own := engine.FolderConfig{ID: "folderOwn001", Name: "Own", Path: filepath.Join(filepath.Dir(accept), "own")}
	for _, folder := range []engine.FolderConfig{docs, music, own} {
		if err := os.MkdirAll(folder.Path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Before 0.9: the received folder was a sync root of its own.
	if err := cloud.Register(docs.Path, "FolderSyncTest", "0.1"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cloud.Unregister(docs.Path); _ = cloud.Unregister(accept); _ = cloud.Unregister(own.Path) })

	shell := &Explorer{Provider: "FolderSyncTest", Version: "0.1", LowLevel: true}
	shell.SetReceived(accept)
	for _, folder := range []engine.FolderConfig{docs, music, own} {
		if err := shell.Prepare(folder); err != nil {
			t.Fatalf("prepare %s: %v", folder.Name, err)
		}
	}
	modified := time.Now()
	for _, dir := range []string{docs.Path, music.Path, own.Path} {
		if err := cloud.CreatePlaceholder(dir, "coming.txt", 3, modified, []byte("coming.txt")); err != nil {
			t.Fatalf("%s is not in a sync root: %v", dir, err)
		}
	}
	// A received folder that stops syncing leaves the place as it is.
	_ = shell.Remove(docs)
	if err := cloud.CreatePlaceholder(music.Path, "more.txt", 3, modified, []byte("more.txt")); err != nil {
		t.Fatalf("the place went with one folder: %v", err)
	}
	shell.ReleaseReceived()
	if err := cloud.CreatePlaceholder(music.Path, "after.txt", 3, modified, []byte("after.txt")); err == nil {
		t.Fatal("the place is still a sync root after ReleaseReceived")
	}
	// The own folder is still its own sync root; a new place is registered on the next Prepare.
	if err := cloud.CreatePlaceholder(own.Path, "still.txt", 3, modified, []byte("still.txt")); err != nil {
		t.Fatalf("the folder chosen elsewhere lost its sync root: %v", err)
	}
	if err := shell.Prepare(music); err != nil {
		t.Fatal(err)
	}
}

// syncDir is an empty folder a sync root can be made in: the test's temp
// folder, or (where Windows refuses sync roots in the temp folder, as
// Windows 11 26300 does: "Incorrect function") one in the home folder,
// removed after the test.
func syncDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	probe := filepath.Join(dir, "probe")
	_ = os.Mkdir(probe, 0o755)
	if err := cloud.Register(probe, "FolderSyncProbe", "0.1"); err == nil {
		_ = cloud.Unregister(probe)
		_ = os.Remove(probe)
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	dir, err = os.MkdirTemp(home, ".foldersync-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func level() slog.Level {
	if os.Getenv("SYNC_TEST_LOG") != "" {
		return slog.LevelDebug
	}
	return slog.LevelWarn
}
