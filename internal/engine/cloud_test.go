package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"

	"streaming-cdn-sync/internal/bucket"
	"streaming-cdn-sync/internal/bucket/buckettest"
	"streaming-cdn-sync/internal/pcp"
	"streaming-cdn-sync/internal/room"
	"streaming-cdn-sync/internal/testroom"
)

// A computer with storage keeps it the same as its folder (uploads, a
// deletion), and another computer downloads from it: with its own keys, or
// through a link the first one signed.
func TestStorage(t *testing.T) {
	store := buckettest.Start("s3cret")
	defer store.Close()
	linkClient = store.Server.Client()
	client, err := bucket.New(store.Config("sync"))
	if err != nil {
		t.Fatal(err)
	}
	client.UseHTTP(store.Server.Client())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	shared := t.TempDir()
	big := make([]byte, 3<<20+4321)
	_, _ = rand.Read(big)
	_ = os.WriteFile(filepath.Join(shared, "a.txt"), []byte("hello storage"), 0o644)
	_ = os.WriteFile(filepath.Join(shared, "big.bin"), big, 0o644)
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: testLogLevel()}))
	laptop, err := New(Config{DeviceID: "laptop", DeviceName: "Laptop", StateDir: t.TempDir(), Settle: 200 * time.Millisecond,
		Folders: []FolderConfig{{ID: "folderDocs01", Name: "Docs", Path: shared}}, Cloud: client, CloudUpload: true, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = laptop.Run(ctx) }()

	eventually(t, "the folder is in storage", 20*time.Second, func() bool {
		a, okA := store.Object("sync/Docs/a.txt")
		b, okB := store.Object("sync/Docs/big.bin")
		return okA && okB && string(a) == "hello storage" && bytes.Equal(b, big)
	})
	record := laptop.folder("folderDocs01").index.Get("big.bin")
	fileID := pcp.FileID(record.Root)
	if _, ok := store.Object("sync/.foldersync/pieces/" + fileID + ".json"); !ok {
		t.Fatal("no piece list in storage")
	}
	eventually(t, "the status counts both files", 5*time.Second, func() bool {
		status := laptop.Status().Cloud
		return status.Enabled && status.Stored == 2 && status.Pending == 0
	})

	// Another computer with the same storage downloads from it.
	deskDir := t.TempDir()
	desk, err := New(Config{DeviceID: "desk", DeviceName: "Desk", StateDir: t.TempDir(),
		Folders: []FolderConfig{{ID: "folderDocs01", Name: "Docs", Path: deskDir}}, Cloud: client, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	partial := filepath.Join(deskDir, "big.bin.part")
	ok, err := desk.transfers.fromOwnStorage(ctx, desk.folder("folderDocs01"), record.Entry, partial)
	if got, _ := os.ReadFile(partial); !ok || err != nil || !bytes.Equal(got, big) {
		t.Fatalf("from own storage: %v %v", ok, err)
	}

	// A computer without keys downloads through a link the laptop signs.
	tablet, err := New(Config{DeviceID: "tablet", DeviceName: "Tablet", StateDir: t.TempDir(), Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	link, _ := json.Marshal(cloudSource{T: "cloud-source", FileID: fileID,
		URL: client.Presign("GET", "sync/Docs/big.bin", time.Hour), Manifest: client.Presign("GET", "sync/.foldersync/pieces/"+fileID+".json", time.Hour),
		Expires: time.Now().Add(3 * time.Hour).UnixMilli()})
	tablet.transfers.onCloudSource(link)
	linked := filepath.Join(t.TempDir(), "big.bin.part")
	ok, err = tablet.transfers.fromLinkedStorage(ctx, nil, record.Entry, linked)
	if got, _ := os.ReadFile(linked); !ok || err != nil || !bytes.Equal(got, big) {
		t.Fatalf("through a link: %v %v", ok, err)
	}

	// A deletion reaches storage.
	_ = os.Remove(filepath.Join(shared, "a.txt"))
	eventually(t, "the deletion reaches storage", 20*time.Second, func() bool {
		_, ok := store.Object("sync/Docs/a.txt")
		return !ok
	})
}

func startWith(t *testing.T, ctx context.Context, origin, id string, folders []FolderConfig, accept string, cloud *bucket.Client) *Engine {
	t.Helper()
	engine, err := New(Config{DeviceID: id, DeviceName: id, StateDir: t.TempDir(), Folders: folders, AcceptRoot: accept,
		Settle: 200 * time.Millisecond, Cloud: cloud, CloudUpload: cloud != nil,
		Logger: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: testLogLevel()})).With("device", id)})
	if err != nil {
		t.Fatal(err)
	}
	member := room.New(room.Config{Origin: origin, Room: "testroom01", Name: id, Key: id + "-key-0123456789abcdef", Caps: Caps(),
		ICEServers: []webrtc.ICEServer{}, NoRelay: true, LoopbackOnly: true, AssumeRelayed: true}, engine, nil)
	engine.Attach(member)
	go func() { _ = engine.Run(ctx) }()
	return engine
}

// Members that reach each other only through the relay move no file
// content over it when the room has storage: one without keys downloads
// through a link the other signs, one with keys straight from storage.
func TestRelayedMembersUseStorage(t *testing.T) {
	store := buckettest.Start("s3cret")
	defer store.Close()
	linkClient = store.Server.Client()
	client, _ := bucket.New(store.Config(""))
	client.UseHTTP(store.Server.Client())
	server := testroom.Start()
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	shared := t.TempDir()
	big := make([]byte, 5<<20+77)
	_, _ = rand.Read(big)
	_ = os.WriteFile(filepath.Join(shared, "big.bin"), big, 0o644)
	laptop := startWith(t, ctx, server.URL, "laptop", []FolderConfig{{ID: "folderDocs01", Name: "Docs", Path: shared}}, "", client)
	eventually(t, "the file is in storage", 20*time.Second, func() bool {
		data, ok := store.Object("Docs/big.bin")
		return ok && bytes.Equal(data, big)
	})
	time.Sleep(time.Second)

	keyless := t.TempDir()
	startWith(t, ctx, server.URL, "phone", nil, keyless, nil)
	eventually(t, "a member without keys has it, through a link", 40*time.Second, func() bool {
		return sameFile(filepath.Join(shared, "big.bin"), filepath.Join(keyless, "Docs", "big.bin"))
	})
	withKeys := t.TempDir()
	startWith(t, ctx, server.URL, "desk", nil, withKeys, client)
	eventually(t, "a member with keys has it, from storage", 40*time.Second, func() bool {
		return sameFile(filepath.Join(shared, "big.bin"), filepath.Join(withKeys, "Docs", "big.bin"))
	})
	if served := laptop.transfers.served.Load(); served != 0 {
		t.Fatalf("%d pieces went through the relay", served)
	}
}
