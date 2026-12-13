package foldersync

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"streaming-cdn-sync/internal/app"
	"streaming-cdn-sync/internal/engine"
)

// The inbox: files other apps share with FolderSync (a chat app's files
// before they expire, say) are put in one folder of the files root. It is
// the phone's own folder: the computers receive it whole, it syncs both
// ways like a chosen folder (a file stays on the phone after a computer has
// it), and it follows the phone from room to room, as the photos do.

// inboxID is the inbox's folder id, the same on every start.
func inboxID(deviceID string) string {
	sum := sha256.Sum256([]byte(deviceID + "\x00inbox"))
	return "in" + hex.EncodeToString(sum[:])[:14]
}

// Inbox is the inbox's folder, made (named name, in the phone's language)
// the first time: the app copies what it is given there.
func Inbox(name string) (string, error) {
	r, err := current()
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(name) == "" {
		return "", errors.New("the inbox needs a name")
	}
	config := r.Config()
	id := inboxID(config.DeviceID)
	for _, folder := range config.Folders {
		if folder.ID == id {
			return folder.Path, os.MkdirAll(folder.Path, 0o755)
		}
	}
	path := newFilesPath(config, name)
	if err := os.MkdirAll(path, 0o755); err != nil {
		return "", err
	}
	err = r.Change(func(c *app.Config) error {
		for _, folder := range c.Folders {
			if folder.ID == id {
				return nil
			}
		}
		c.Folders = append(c.Folders, engine.FolderConfig{ID: id, Name: cleanName(name), Path: path})
		return nil
	})
	return path, err
}

// InboxPlace is a free path in the inbox for a file named name ("name (2).ext"
// when one is there already): where the app copies a shared file.
func InboxPlace(inbox, name string) string {
	name = cleanName(filepath.Base(name))
	extension := filepath.Ext(name)
	stem := strings.TrimSuffix(name, extension)
	if stem == "" {
		stem, extension = name, ""
	}
	for n := 1; ; n++ {
		candidate := filepath.Join(inbox, name)
		if n > 1 {
			candidate = filepath.Join(inbox, stem+" ("+strconv.Itoa(n)+")"+extension)
		}
		if _, err := os.Lstat(candidate); errors.Is(err, os.ErrNotExist) {
			return candidate
		}
	}
}

// phoneOwn: the photo folders and the inbox, which follow the phone from
// room to room; the rest are the room's.
func phoneOwn(folders []engine.FolderConfig, deviceID string) (own, room []engine.FolderConfig) {
	inbox := inboxID(deviceID)
	for _, folder := range folders {
		if folder.Access == engine.AccessSend || folder.ID == inbox {
			own = append(own, folder)
		} else {
			room = append(room, folder)
		}
	}
	return own, room
}

// switchRoom moves the phone to room ("" leaves), taking its own folders along.
func switchRoom(c *app.Config, room string) {
	own, _ := phoneOwn(c.Folders, c.DeviceID)
	c.SwitchRoom(room)
	_, rest := phoneOwn(c.Folders, c.DeviceID)
	c.Folders = append(rest, own...)
}
