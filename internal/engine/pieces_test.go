package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"streaming-cdn-sync/internal/index"
	"streaming-cdn-sync/internal/pcp"
	"streaming-cdn-sync/internal/testroom"
)

// A partial file from an interrupted download: its good pieces are kept,
// the rest (missing or damaged) fetched again.
func TestPartialResumes(t *testing.T) {
	data := make([]byte, 3<<20+777)
	_, _ = rand.Read(data)
	content, err := pcp.HashReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	partial := filepath.Join(t.TempDir(), "big.bin"+index.PartialSuffix)
	broken := append([]byte(nil), data...)
	broken[2<<20+5] ^= 0xff                 // piece 2 damaged
	copy(broken[3<<20:], make([]byte, 777)) // piece 3 never arrived
	_ = os.WriteFile(partial, broken, 0o644)
	entry := index.Entry{Path: "big.bin", Size: int64(len(data)), Root: content.Root, PieceSize: content.PieceSize}
	transfers := newTransfers(&Engine{})
	file, held, err := transfers.openPartial(partial, entry, content.Hashes)
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	if want := []bool{true, true, false, false}; len(held) != 4 || held[0] != want[0] || held[1] != want[1] || held[2] || held[3] {
		t.Fatalf("held %v", held)
	}
	// What the last attempt checked is remembered: no second read.
	transfers.remember(partial, entry.Root, []bool{true, true, true, false})
	file, held, _ = transfers.openPartial(partial, entry, content.Hashes)
	file.Close()
	if !held[2] {
		t.Fatal("the remembered pieces were not used")
	}
	// A different file at the same path starts over.
	other := entry
	other.Size++
	file, held, _ = transfers.openPartial(partial, other, content.Hashes)
	file.Close()
	for _, have := range held {
		if have {
			t.Fatal("pieces of another file were kept")
		}
	}
}

// Two computers have a file; a third takes its pieces from both at once.
func TestDownloadFromSeveralMembers(t *testing.T) {
	server := testroom.Start()
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	shared := t.TempDir()
	big := make([]byte, 24<<20+4321)
	_, _ = rand.Read(big)
	_ = os.WriteFile(filepath.Join(shared, "big.bin"), big, 0o644)
	laptop := startDevice(t, ctx, server.URL, "laptop", "Laptop", []FolderConfig{{ID: "folderDocs01", Name: "Docs", Path: shared}}, "")
	time.Sleep(300 * time.Millisecond)
	deskRoot := t.TempDir()
	desk := startDevice(t, ctx, server.URL, "desk", "Desk", nil, deskRoot)
	eventually(t, "the second computer has the file", 30*time.Second, func() bool {
		return sameFile(filepath.Join(shared, "big.bin"), filepath.Join(deskRoot, "Docs", "big.bin"))
	})
	time.Sleep(time.Second) // both indexes list it
	// A third computer that has not taken the folder in: connected to both,
	// it downloads the file once, so what each served is what it took.
	tablet := startDevice(t, ctx, server.URL, "tablet", "Tablet", nil, "")
	eventually(t, "the third computer is connected to both", 30*time.Second, func() bool {
		return len(tablet.engine.syncPeers()) == 2
	})
	record := laptop.engine.folder("folderDocs01").index.Get("big.bin")
	for _, peer := range tablet.engine.syncPeers() {
		tablet.engine.mu.Lock()
		peer.roots[record.Root] = true // as their indexes would say
		tablet.engine.mu.Unlock()
	}
	laptopBefore, deskBefore := laptop.engine.transfers.served.Load(), desk.engine.transfers.served.Load()
	partial := filepath.Join(t.TempDir(), "big.bin"+index.PartialSuffix)
	if err := tablet.engine.transfers.swarmDownload(ctx, tablet.engine.transfers.sources(record.Root), record.Entry, partial); err != nil {
		t.Fatal(err)
	}
	if !sameFile(partial, filepath.Join(shared, "big.bin")) {
		t.Fatal("the download differs")
	}
	fromLaptop := laptop.engine.transfers.served.Load() - laptopBefore
	fromDesk := desk.engine.transfers.served.Load() - deskBefore
	t.Logf("pieces served: laptop %d, desk %d", fromLaptop, fromDesk)
	if fromLaptop == 0 || fromDesk == 0 || fromLaptop+fromDesk < int64(pcp.PieceCount(record.Size, record.PieceSize)) {
		t.Fatalf("the download did not use both members: laptop %d, desk %d", fromLaptop, fromDesk)
	}
}
