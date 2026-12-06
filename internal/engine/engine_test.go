package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"

	"streaming-cdn-sync/internal/room"
	"streaming-cdn-sync/internal/testroom"
)

type device struct {
	engine *Engine
	root   string
}

func startDevice(t *testing.T, ctx context.Context, origin, id, name string, folders []FolderConfig, acceptRoot string) *device {
	t.Helper()
	engine, err := New(Config{
		DeviceID: id, DeviceName: name, StateDir: t.TempDir(), Folders: folders, AcceptRoot: acceptRoot,
		Settle: 200 * time.Millisecond, Logger: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: testLogLevel()})).With("device", name),
	})
	if err != nil {
		t.Fatal(err)
	}
	member := room.New(room.Config{
		Origin: origin, Room: "testroom01", Name: name, Key: strings.Repeat(id, 16)[:24], Caps: Caps(),
		ICEServers: []webrtc.ICEServer{}, NoRelay: true, LoopbackOnly: true,
	}, engine, nil)
	engine.Attach(member)
	run(t, ctx, engine)
	return &device{engine: engine, root: acceptRoot}
}

// run runs the engine until ctx ends, and has the test wait for it to stop
// before the test's folders are removed (cleanups run last first): an
// engine still saving into one would make the removal fail.
func run(t *testing.T, ctx context.Context, engine *Engine) {
	stopped := make(chan struct{})
	go func() { _ = engine.Run(ctx); close(stopped) }()
	t.Cleanup(func() {
		select {
		case <-stopped:
		case <-time.After(10 * time.Second):
			t.Error("the engine did not stop")
		}
	})
}

func eventually(t *testing.T, what string, within time.Duration, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out: %s", what)
}

func sameFile(a, b string) bool {
	left, errA := os.ReadFile(a)
	right, errB := os.ReadFile(b)
	return errA == nil && errB == nil && bytes.Equal(left, right)
}

// Two devices in one room, over real WebRTC connections: a folder shared on
// one arrives on the other (a multi-piece file included), then edits,
// deletions and a rename travel both ways.
func TestTwoDevicesSync(t *testing.T) {
	server := testroom.Start()
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	shared := t.TempDir()
	big := make([]byte, 3<<20+12345)
	_, _ = rand.Read(big)
	_ = os.MkdirAll(filepath.Join(shared, "sub"), 0o755)
	_ = os.WriteFile(filepath.Join(shared, "a.txt"), []byte("hello from laptop"), 0o644)
	_ = os.WriteFile(filepath.Join(shared, "sub", "big.bin"), big, 0o644)

	startDevice(t, ctx, server.URL, "laptop", "Laptop", []FolderConfig{{ID: "folderDocs01", Name: "Docs", Path: shared}}, "")
	time.Sleep(300 * time.Millisecond)
	acceptRoot := t.TempDir()
	startDevice(t, ctx, server.URL, "desk", "Desktop", nil, acceptRoot)
	copyDir := filepath.Join(acceptRoot, "Docs")

	eventually(t, "the shared folder arrives", 30*time.Second, func() bool {
		return sameFile(filepath.Join(shared, "a.txt"), filepath.Join(copyDir, "a.txt")) &&
			sameFile(filepath.Join(shared, "sub", "big.bin"), filepath.Join(copyDir, "sub", "big.bin"))
	})

	// An edit on the receiving side goes back.
	time.Sleep(300 * time.Millisecond)
	_ = os.WriteFile(filepath.Join(copyDir, "a.txt"), []byte("edited on the desktop"), 0o644)
	eventually(t, "an edit travels back", 20*time.Second, func() bool {
		data, _ := os.ReadFile(filepath.Join(shared, "a.txt"))
		return string(data) == "edited on the desktop"
	})

	// A new file and a deletion on the sharing side.
	_ = os.WriteFile(filepath.Join(shared, "new.txt"), []byte("new"), 0o644)
	_ = os.Remove(filepath.Join(shared, "sub", "big.bin"))
	eventually(t, "a new file and a deletion arrive", 20*time.Second, func() bool {
		_, err := os.Stat(filepath.Join(copyDir, "sub", "big.bin"))
		return os.IsNotExist(err) && sameFile(filepath.Join(shared, "new.txt"), filepath.Join(copyDir, "new.txt"))
	})
	// The deleted file waits in the trash inside the receiving folder (its own
	// drive), and the trash itself is never synced.
	if kept, _ := filepath.Glob(filepath.Join(copyDir, TrashDir, "*", "sub", "big.bin")); len(kept) != 1 {
		t.Fatalf("the deleted file is not in the folder's trash: %v", kept)
	}
	time.Sleep(time.Second)
	if _, err := os.Stat(filepath.Join(shared, TrashDir)); !os.IsNotExist(err) {
		t.Fatalf("the trash was synced to the other device: %v", err)
	}

	// A rename: the content is already on the other side and is copied there, not sent again.
	_ = os.Rename(filepath.Join(shared, "new.txt"), filepath.Join(shared, "renamed.txt"))
	eventually(t, "a rename arrives", 20*time.Second, func() bool {
		_, err := os.Stat(filepath.Join(copyDir, "new.txt"))
		return os.IsNotExist(err) && sameFile(filepath.Join(shared, "renamed.txt"), filepath.Join(copyDir, "renamed.txt"))
	})
}

func testLogLevel() slog.Level {
	if os.Getenv("SYNC_TEST_LOG") != "" {
		return slog.LevelDebug
	}
	return slog.LevelWarn
}
