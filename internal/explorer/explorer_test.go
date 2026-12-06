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
	accept := t.TempDir()
	shell := &Explorer{Provider: "FolderSyncTest", Version: "0.1", LowLevel: true, Logger: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level()}))}
	start(t, ctx, server.URL, "desk", nil, accept, shell)
	local := filepath.Join(accept, "Docs", "a.txt")
	defer cloud.Unregister(filepath.Join(accept, "Docs"))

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

func level() slog.Level {
	if os.Getenv("SYNC_TEST_LOG") != "" {
		return slog.LevelDebug
	}
	return slog.LevelWarn
}
