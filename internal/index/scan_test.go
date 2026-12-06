package index

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestScanFindsNewEditedAndDeletedFiles(t *testing.T) {
	root := t.TempDir()
	folder, err := Open(filepath.Join(t.TempDir(), "index.json"), "folder01", "Projects")
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		full := filepath.Join(root, filepath.FromSlash(name))
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.txt", "one")
	write("docs/b.txt", "two")
	write("docs/~$lock.docx", "editor lock")
	write("c.txt"+PartialSuffix, "half a download")

	first, err := folder.Scan(root, "dev1", "Laptop", 0)
	if err != nil || len(first.Changed) != 2 {
		t.Fatalf("first scan %+v %v", first.Changed, err)
	}
	if again, _ := folder.Scan(root, "dev1", "Laptop", 0); len(again.Changed) != 0 {
		t.Fatalf("an unchanged folder changed: %+v", again.Changed)
	}

	// Edit a.txt (different size), touch b.txt without changing it, delete nothing yet.
	write("a.txt", "one, edited")
	later := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(filepath.Join(root, "docs", "b.txt"), later, later)
	edited, _ := folder.Scan(root, "dev1", "Laptop", 0)
	if len(edited.Changed) != 1 || edited.Changed[0].Path != "a.txt" || edited.Changed[0].Version["dev1"] != 2 {
		t.Fatalf("edit %+v", edited.Changed)
	}

	_ = os.Remove(filepath.Join(root, "docs", "b.txt"))
	removed, _ := folder.Scan(root, "dev1", "Laptop", 0)
	if len(removed.Changed) != 1 || !removed.Changed[0].Deleted || removed.Changed[0].Version["dev1"] != 2 {
		t.Fatalf("delete %+v", removed.Changed)
	}

	// The index survives a restart, and "since" lists changes in order.
	if err := folder.Save(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(folder.file, "folder01", "Projects")
	if err != nil || len(reopened.All()) != 2 || reopened.Seq != folder.Seq {
		t.Fatalf("reopen %v %v", reopened.All(), err)
	}
	entries, seq := reopened.Since(2)
	if seq != 4 || len(entries) != 2 || entries[0].Path != "a.txt" || entries[1].Path != "docs/b.txt" {
		t.Fatalf("since %+v %d", entries, seq)
	}
}

// A file still being copied in is not indexed until the copy is done and it has held still.
func TestScanWaitsForAFileToSettle(t *testing.T) {
	root := t.TempDir()
	folder, _ := Open(filepath.Join(t.TempDir(), "index.json"), "folder01", "Projects")
	full := filepath.Join(root, "big.bin")
	writer, err := os.OpenFile(full, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = writer.Write(make([]byte, 1<<20))
	// (The Mac cannot tell who holds a file; there the settle time alone decides.)
	if runtime.GOOS != "darwin" {
		if result, _ := folder.Scan(root, "dev1", "Laptop", 0); len(result.Changed) != 0 || result.Unsettled != 1 {
			t.Fatalf("indexed while a writer holds it: %+v", result)
		}
	}
	_, _ = writer.Write(make([]byte, 1<<20))
	_ = writer.Close()
	settle := 300 * time.Millisecond
	if result, _ := folder.Scan(root, "dev1", "Laptop", settle); len(result.Changed) != 0 || result.Unsettled != 1 {
		t.Fatalf("indexed before it held still: %+v", result)
	}
	time.Sleep(settle + 50*time.Millisecond)
	result, _ := folder.Scan(root, "dev1", "Laptop", settle)
	if len(result.Changed) != 1 || result.Changed[0].Size != 2<<20 || result.Unsettled != 0 {
		t.Fatalf("settled file %+v", result)
	}
	// Briefly missing (saved by rename) is not a deletion; gone for the settle time is.
	_ = os.Remove(full)
	if result, _ := folder.Scan(root, "dev1", "Laptop", settle); len(result.Changed) != 0 || result.Unsettled != 1 {
		t.Fatalf("deleted at once: %+v", result)
	}
	time.Sleep(settle + 50*time.Millisecond)
	if result, _ := folder.Scan(root, "dev1", "Laptop", settle); len(result.Changed) != 1 || !result.Changed[0].Deleted {
		t.Fatalf("deletion %+v", result)
	}
}

// The watcher's single-path checks: an ordinary save is taken in after the short
// settle time; a held file shows as incoming; a removed directory takes its files with it.
func TestScanPaths(t *testing.T) {
	root := t.TempDir()
	folder, _ := Open(filepath.Join(t.TempDir(), "index.json"), "folder01", "Projects")
	_ = os.MkdirAll(filepath.Join(root, "photos"), 0o755)
	for _, name := range []string{"photos/1.jpg", "photos/2.jpg", "note.txt"} {
		_ = os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte(name), 0o644)
	}
	settle := 200 * time.Millisecond
	if result := folder.ScanPaths(root, []string{"note.txt", "photos"}, "dev1", "Laptop", settle); len(result.Changed) != 0 || result.Unsettled != 3 {
		t.Fatalf("first look %+v", result)
	}
	if incoming := folder.Incoming(); len(incoming) != 3 {
		t.Fatalf("incoming %+v", incoming)
	}
	time.Sleep(settle + 50*time.Millisecond)
	if result := folder.ScanPaths(root, []string{"note.txt", "photos"}, "dev1", "Laptop", settle); len(result.Changed) != 3 {
		t.Fatalf("settled %+v", result)
	}
	if incoming := folder.Incoming(); len(incoming) != 0 {
		t.Fatalf("still incoming %+v", incoming)
	}
	_ = os.RemoveAll(filepath.Join(root, "photos"))
	folder.ScanPaths(root, []string{"photos"}, "dev1", "Laptop", settle)
	time.Sleep(settle + 50*time.Millisecond)
	result := folder.ScanPaths(root, []string{"photos"}, "dev1", "Laptop", settle)
	if len(result.Changed) != 2 || !result.Changed[0].Deleted || !result.Changed[1].Deleted {
		t.Fatalf("directory removal %+v", result)
	}
}

// The app's own names (trash, partial downloads) are never a synced path.
func TestCleanPathRefusesAppNames(t *testing.T) {
	for _, path := range []string{".drop-sync-trash/20261206-120000/a.txt", "sub/.drop-sync-trash/a.txt", ".drop-sync"} {
		if _, err := CleanPath(path); err == nil {
			t.Errorf("%q was accepted", path)
		}
	}
	if _, err := CleanPath("sub/drop-sync.txt"); err != nil {
		t.Errorf("an ordinary name was refused: %v", err)
	}
}

// A send-only folder (a phone's photos) sends what is added, leaves hidden
// files and folders out, and does not take a file removed here as deleted.
func TestSendOnlyKeepsRemovedFilesAndSkipsHidden(t *testing.T) {
	root := t.TempDir()
	folder, _ := Open(filepath.Join(t.TempDir(), "index.json"), "photos01", "Phone")
	folder.SendOnly(true)
	_ = os.MkdirAll(filepath.Join(root, "Camera"), 0o755)
	_ = os.MkdirAll(filepath.Join(root, ".thumbnails"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "Camera", "IMG_1.jpg"), []byte("one"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "Camera", ".pending-1767000000-IMG_2.jpg"), []byte("two"), 0o644)
	_ = os.WriteFile(filepath.Join(root, ".thumbnails", "1.jpg"), []byte("thumb"), 0o644)
	result, _ := folder.Scan(root, "phone", "Phone", 0)
	if len(result.Changed) != 1 || result.Changed[0].Path != "Camera/IMG_1.jpg" {
		t.Fatalf("scanned %+v", result.Changed)
	}
	_ = os.Remove(filepath.Join(root, "Camera", "IMG_1.jpg"))
	for i := 0; i < 2; i++ {
		result, _ = folder.Scan(root, "phone", "Phone", 0)
		if len(result.Changed) != 0 {
			t.Fatalf("a removed photo became a deletion: %+v", result.Changed)
		}
	}
	if record := folder.Get("Camera/IMG_1.jpg"); record == nil || record.Deleted {
		t.Fatalf("the removed photo's record: %+v", record)
	}
	result = folder.ScanPaths(root, []string{"Camera/IMG_1.jpg", ".thumbnails/1.jpg"}, "phone", "Phone", 0)
	if len(result.Changed) != 0 {
		t.Fatalf("a watched removal or a hidden file was taken in: %+v", result.Changed)
	}
}
