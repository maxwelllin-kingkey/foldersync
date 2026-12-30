package index

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
	"unicode"
)

// Entry is one file of a synced folder as every device describes it on the wire.
type Entry struct {
	Path      string  `json:"path"`
	Size      int64   `json:"size"`
	Mtime     int64   `json:"mtime"`
	Root      string  `json:"root,omitempty"`
	PieceSize int64   `json:"pieceSize,omitempty"`
	Deleted   bool    `json:"deleted,omitempty"`
	Version   Version `json:"version"`
	By        string  `json:"by,omitempty"`
}

// SameContent: both are deletions, or both hold the same bytes.
func (e Entry) SameContent(other Entry) bool {
	if e.Deleted || other.Deleted {
		return e.Deleted == other.Deleted
	}
	return e.Root == other.Root && e.Size == other.Size
}

var reservedNames = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true}

// ErrBadPath: a path another device sent that may not be written.
var ErrBadPath = errors.New("index: path is not a plain relative path")

// CleanPath checks a relative path from another device: "/"-separated, no
// "..", no drive or root, no control or Windows-forbidden characters, no
// reserved device names, no trailing dot or space in any part, at most 400
// characters, no part named .drop-sync… (the app's own). Anything else could
// write outside the folder or not at all.
func CleanPath(value string) (string, error) {
	if value == "" || len(value) > 400 || strings.HasPrefix(value, "/") || strings.Contains(value, "\\") {
		return "", ErrBadPath
	}
	if path.Clean(value) != value {
		return "", ErrBadPath
	}
	for _, part := range strings.Split(value, "/") {
		if part == "" || part == "." || part == ".." || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return "", ErrBadPath
		}
		// The app's own names (the trash, partial downloads) are never synced,
		// and another device may not write into them.
		if strings.HasPrefix(part, ".drop-sync") {
			return "", ErrBadPath
		}
		for _, r := range part {
			if r < 0x20 || strings.ContainsRune(`<>:"|?*`, r) || unicode.Is(unicode.Bidi_Control, r) {
				return "", ErrBadPath
			}
		}
		base := strings.ToUpper(part)
		if dot := strings.IndexByte(base, '.'); dot >= 0 {
			base = base[:dot]
		}
		if reservedNames[base] {
			return "", ErrBadPath
		}
	}
	return value, nil
}

// Valid checks an entry from another device.
func (e Entry) Valid() error {
	if _, err := CleanPath(e.Path); err != nil {
		return err
	}
	if len(e.Version) == 0 || len(e.Version) > 64 {
		return errors.New("index: version vector is empty or too large")
	}
	if e.Deleted {
		return nil
	}
	if e.Size < 0 || len(e.Root) != 43 || e.PieceSize < 1<<20 {
		return errors.New("index: content description is not valid")
	}
	return nil
}

// ConflictPath names the copy that keeps the losing side of a conflict:
// "report (conflict Laptop 2026-11-29 1530).docx". Every device must make the
// same name, so its language comes from the names themselves: 衝突 when the
// file's path or the device's name has Chinese characters.
func ConflictPath(original, device string, at time.Time) string {
	dir, file := path.Split(original)
	ext := path.Ext(file)
	stem := strings.TrimSuffix(file, ext)
	if stem == "" {
		stem, ext = file, ""
	}
	device = strings.Map(func(r rune) rune {
		if r < 0x20 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, device)
	if len(device) > 32 {
		device = device[:32]
	}
	word := "conflict"
	if strings.ContainsFunc(original+device, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
		word = "衝突"
	}
	return dir + fmt.Sprintf("%s (%s %s %s)%s", stem, word, strings.TrimSpace(device), at.Format("2006-01-02 1504"), ext)
}
