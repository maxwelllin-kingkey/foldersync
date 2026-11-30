package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"streaming-cdn-sync/internal/testroom"
)

// shareSetup: a computer serves two of a folder's three files as a share
// link with the given access; a member of the link's room takes them in.
func shareSetup(t *testing.T, ctx context.Context, access string) (shared, copyDir string) {
	server := testroom.Start()
	t.Cleanup(server.Close)
	shared = t.TempDir()
	_ = os.MkdirAll(filepath.Join(shared, "sub"), 0o755)
	_ = os.WriteFile(filepath.Join(shared, "a.txt"), []byte("shared a"), 0o644)
	_ = os.WriteFile(filepath.Join(shared, "b.txt"), []byte("not shared"), 0o644)
	_ = os.WriteFile(filepath.Join(shared, "sub", "c.txt"), []byte("shared c"), 0o644)
	startDevice(t, ctx, server.URL, "owner", "Owner", []FolderConfig{{ID: "shareFolder01", Name: "Report", Path: shared, Only: []string{"a.txt", "sub/c.txt"}, Access: access}}, "")
	time.Sleep(300 * time.Millisecond)
	acceptRoot := t.TempDir()
	startDevice(t, ctx, server.URL, "guest", "Guest", nil, acceptRoot)
	copyDir = filepath.Join(acceptRoot, "Report")
	eventually(t, "the shared files arrive", 20*time.Second, func() bool {
		return sameFile(filepath.Join(shared, "a.txt"), filepath.Join(copyDir, "a.txt")) &&
			sameFile(filepath.Join(shared, "sub", "c.txt"), filepath.Join(copyDir, "sub", "c.txt"))
	})
	time.Sleep(time.Second)
	if _, err := os.Stat(filepath.Join(copyDir, "b.txt")); err == nil {
		t.Fatal("a file not in the share link reached its member")
	}
	return shared, copyDir
}

func readText(path string) string {
	data, _ := os.ReadFile(path)
	return string(data)
}

// A read-only link: its members get the files, and nothing they do comes back.
func TestReadOnlyShare(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	shared, copyDir := shareSetup(t, ctx, AccessRead)
	_ = os.WriteFile(filepath.Join(copyDir, "a.txt"), []byte("changed by the guest"), 0o644)
	_ = os.WriteFile(filepath.Join(copyDir, "new.txt"), []byte("added by the guest"), 0o644)
	_ = os.Remove(filepath.Join(copyDir, "sub", "c.txt"))
	time.Sleep(3 * time.Second)
	if readText(filepath.Join(shared, "a.txt")) != "shared a" || readText(filepath.Join(shared, "sub", "c.txt")) != "shared c" {
		t.Fatal("a read-only link let its member change the files")
	}
	if _, err := os.Stat(filepath.Join(shared, "new.txt")); err == nil {
		t.Fatal("a read-only link let its member add a file")
	}
	// The owner's own edits still reach the member.
	_ = os.WriteFile(filepath.Join(shared, "sub", "c.txt"), []byte("owner's new c"), 0o644)
	eventually(t, "the owner's edit reaches the member", 20*time.Second, func() bool {
		return readText(filepath.Join(copyDir, "sub", "c.txt")) == "owner's new c"
	})
}

// An edit link: new versions of the shared files come back; new files and deletions do not.
func TestEditShare(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	shared, copyDir := shareSetup(t, ctx, AccessEdit)
	_ = os.WriteFile(filepath.Join(copyDir, "a.txt"), []byte("changed by the guest"), 0o644)
	_ = os.WriteFile(filepath.Join(copyDir, "new.txt"), []byte("added by the guest"), 0o644)
	_ = os.Remove(filepath.Join(copyDir, "sub", "c.txt"))
	eventually(t, "the guest's new version comes back", 20*time.Second, func() bool {
		return readText(filepath.Join(shared, "a.txt")) == "changed by the guest"
	})
	time.Sleep(2 * time.Second)
	if _, err := os.Stat(filepath.Join(shared, "new.txt")); err == nil {
		t.Fatal("an edit link let its member add a file")
	}
	if readText(filepath.Join(shared, "sub", "c.txt")) != "shared c" {
		t.Fatal("an edit link let its member delete a file")
	}
}

func TestRelayMeter(t *testing.T) {
	file := filepath.Join(t.TempDir(), "relay.json")
	meter := NewRelayMeter(file, 1000)
	meter.Add(600)
	if meter.Left() != 400 {
		t.Fatalf("left %d", meter.Left())
	}
	meter.Add(500)
	if meter.Left() > 0 {
		t.Fatal("the allowance is used up")
	}
	again := NewRelayMeter(file, 1000)
	if used, _ := again.Usage(); used != 600 {
		t.Fatalf("kept %d (saved at the first add)", used)
	}
	again.Day = "2000-01-01"
	if again.Left() != 1000 {
		t.Fatal("a new day starts over")
	}
	var none *RelayMeter
	if none.Left() <= 0 {
		t.Fatal("no meter: no limit")
	}
}
