package pcp

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
)

// The test vectors of PCP/1 §10: another implementation agrees with these or is wrong.
func TestVectors(t *testing.T) {
	pieceA := PieceHash(bytes.Repeat([]byte("a"), 1048576))
	pieceB := PieceHash([]byte("pcp"))
	if pieceA != "m8GyooiyavclejYneuOBan1PFuicHn530KXEi61is2A" {
		t.Fatalf("piece A %s", pieceA)
	}
	if pieceB != "m7RI9Fa4ErBMe5Jw01NAsWjkQK9MtQrODuqjHDRWUM8" {
		t.Fatalf("piece B %s", pieceB)
	}
	root, err := Root([]string{pieceA, pieceB})
	if err != nil || root != "-iG5RKLcplfmU-QstFFqEUfSNX_4a1p6aOt0e4kRPOU" {
		t.Fatalf("root %s %v", root, err)
	}
	if got := hex.EncodeToString(FrameChunk(7, []byte("pcp"))); got != "00000007706370" {
		t.Fatalf("frame %s", got)
	}
	id, data, err := UnframeChunk(FrameChunk(7, []byte("pcp")))
	if err != nil || id != 7 || string(data) != "pcp" {
		t.Fatalf("unframe %d %q %v", id, data, err)
	}
}

func TestPieceSize(t *testing.T) {
	cases := map[int64]int64{0: MinPieceSize, 1: MinPieceSize, 2048 << 20: MinPieceSize, 2048<<20 + 1: MinPieceSize + PieceStep, 10 << 30: 5 << 20}
	for size, want := range cases {
		if got := PieceSize(size); got != want {
			t.Errorf("PieceSize(%d) = %d, want %d", size, got, want)
		}
		if count := PieceCount(size, PieceSize(size)); count < 1 || count > MaxPieces {
			t.Errorf("PieceCount(%d) = %d", size, count)
		}
	}
}

func TestHashReaderMatchesPieces(t *testing.T) {
	data := append(bytes.Repeat([]byte("a"), 1048576), []byte("pcp")...)
	content, err := HashReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if content.Root != "-iG5RKLcplfmU-QstFFqEUfSNX_4a1p6aOt0e4kRPOU" || len(content.Hashes) != 2 {
		t.Fatalf("content %+v", content)
	}
	empty, err := HashReader(strings.NewReader(""), 0)
	if err != nil || len(empty.Hashes) != 1 || empty.Hashes[0] != PieceHash(nil) {
		t.Fatalf("empty %+v %v", empty, err)
	}
	// PCP/1 §7.2: 8–64 of letters, digits and "-".
	if id := FileID(content.Root); id != "sfa21b944a2dca657e653e42cb4516a1147d2357f" {
		t.Fatalf("file id %s", id)
	}
	if FileID("not a root") != "" {
		t.Fatal("a bad root has no id")
	}
}
