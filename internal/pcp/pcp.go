// Package pcp holds the parts of the Peer Channel Protocol (PCP/1,
// docs/PEER_CHANNEL_PROTOCOL.md) that the desktop sync app shares with the web Drop:
// piece sizes, piece and root hashes, the bulk-channel chunk framing and the
// control packets.
package pcp

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
)

const (
	// MinPieceSize is the smallest piece (§7.3).
	MinPieceSize = 1 << 20
	// PieceStep: a piece is a multiple of 64 KiB.
	PieceStep = 64 << 10
	// MaxPieces is the most pieces a file is cut into.
	MaxPieces = 2048
	// ChunkData is the most data in one bulk chunk (§8.2).
	ChunkData = 64 << 10
	// MaxControl is the largest control message a sender may send, in UTF-16 units (§6.1).
	MaxControl = 245760
	// MaxControlReceive is the largest a receiver accepts.
	MaxControlReceive = 524288
	// ControlChannel and BulkChannel are the negotiated channel ids (§5.2).
	ControlChannel = 0
	BulkChannel    = 1
	// Protocol, Version and App are the handshake values (§6.2).
	Protocol = "pcp"
	Version  = 1
	App      = "drop"
	// CapSync is the folder-sync capability (docs/FOLDER_SYNC.md §4).
	CapSync = "sync/1"
)

// PieceSize is the piece size for a file of size bytes: at least 1 MiB, a
// multiple of 64 KiB, and large enough that the file has at most 2048 pieces.
func PieceSize(size int64) int64 {
	perPiece := (size + MaxPieces - 1) / MaxPieces
	steps := (perPiece + PieceStep - 1) / PieceStep
	piece := steps * PieceStep
	if piece < MinPieceSize {
		return MinPieceSize
	}
	return piece
}

// PieceCount is max(1, ceil(size / pieceSize)).
func PieceCount(size, pieceSize int64) int {
	if size <= 0 {
		return 1
	}
	return int((size + pieceSize - 1) / pieceSize)
}

// Encode is unpadded base64url, the form every hash takes on the wire.
func Encode(sum []byte) string { return base64.RawURLEncoding.EncodeToString(sum) }

// Decode reverses Encode for a 32-byte hash.
func Decode(value string) ([]byte, error) {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return nil, err
	}
	if len(raw) != sha256.Size {
		return nil, errors.New("pcp: hash is not 32 bytes")
	}
	return raw, nil
}

// PieceHash is SHA-256 of the piece's bytes (§9.1).
func PieceHash(piece []byte) string {
	sum := sha256.Sum256(piece)
	return Encode(sum[:])
}

// Root is SHA-256 over the raw piece hashes in order (§9.2).
func Root(pieceHashes []string) (string, error) {
	digest := sha256.New()
	for _, hash := range pieceHashes {
		raw, err := Decode(hash)
		if err != nil {
			return "", err
		}
		digest.Write(raw)
	}
	return Encode(digest.Sum(nil)), nil
}

// Content is a file's piece hashes and root.
type Content struct {
	Size      int64
	PieceSize int64
	Hashes    []string
	Root      string
}

// HashReader cuts size bytes from r into pieces and hashes them.
func HashReader(r io.Reader, size int64) (Content, error) {
	pieceSize := PieceSize(size)
	count := PieceCount(size, pieceSize)
	content := Content{Size: size, PieceSize: pieceSize, Hashes: make([]string, 0, count)}
	buffer := make([]byte, pieceSize)
	remaining := size
	for index := 0; index < count; index++ {
		want := pieceSize
		if remaining < want {
			want = remaining
		}
		if _, err := io.ReadFull(r, buffer[:want]); err != nil {
			return Content{}, err
		}
		content.Hashes = append(content.Hashes, PieceHash(buffer[:want]))
		remaining -= want
	}
	root, err := Root(content.Hashes)
	if err != nil {
		return Content{}, err
	}
	content.Root = root
	return content, nil
}

// FileID is the id a synced content is shared under: the same bytes have the
// same id in every folder on every device, so any holder can serve them. It
// is "s" and the first 20 bytes of the root in hex: PCP/1 §7.2 allows only
// letters, digits and "-" in a file id, and base64url has "_".
func FileID(root string) string {
	raw, err := Decode(root)
	if err != nil {
		return ""
	}
	return "s" + hex.EncodeToString(raw[:20])
}

// FrameChunk prefixes a bulk chunk with its request id (4 bytes, big endian).
func FrameChunk(requestID uint32, data []byte) []byte {
	frame := make([]byte, 4+len(data))
	binary.BigEndian.PutUint32(frame, requestID)
	copy(frame[4:], data)
	return frame
}

// UnframeChunk splits a bulk chunk into its request id and data.
func UnframeChunk(frame []byte) (uint32, []byte, error) {
	if len(frame) < 4 {
		return 0, nil, errors.New("pcp: chunk shorter than its header")
	}
	return binary.BigEndian.Uint32(frame), frame[4:], nil
}
