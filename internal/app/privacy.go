package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"streaming-cdn-sync/internal/engine"
)

// PrivateWords are the settings' words that must never leave this computer
// in an error report: room and share codes (and their bodies, which web
// addresses and storage names use), the device's name, folder and
// share-link names and paths, and the storage settings. The report package
// takes these out besides what its patterns find.
func PrivateWords(config Config) []string {
	words := []string{config.DeviceName, config.Key, config.AcceptRoot}
	code := func(room string) {
		words = append(words, room)
		if ValidRoom(room) {
			words = append(words, room[:len(room)-roomCheckLength])
		}
	}
	code(config.Room)
	folders := append([]engine.FolderConfig(nil), config.Folders...)
	for room, list := range config.RoomFolders {
		code(room)
		folders = append(folders, list...)
	}
	for _, folder := range folders {
		words = append(words, folder.Name, folder.Path, filepath.Base(folder.Path), folder.Store)
		words = append(words, folder.Only...)
	}
	for _, share := range config.Shares {
		code(share.ID)
		code(share.Room())
		words = append(words, share.Name)
		for _, file := range share.Files {
			words = append(words, file.Path, filepath.Base(file.Path))
		}
	}
	if storage := config.Storage; storage != nil {
		words = append(words, storage.Endpoint, storage.Bucket, storage.Prefix, storage.AccessKey)
	}
	out := words[:0]
	for _, word := range words {
		if word = strings.TrimSpace(word); len(word) >= 3 {
			out = append(out, word)
		}
	}
	return out
}

// ReadConfig reads the settings as they are on disk, without changing or
// saving anything (for a process that only needs to look, such as the
// notification icon's error reports).
func ReadConfig(dir string) Config {
	var config Config
	if data, err := os.ReadFile(filepath.Join(dir, "config.json")); err == nil {
		_ = json.Unmarshal(data, &config)
	}
	if config.Origin == "" {
		config.Origin = DefaultOrigin
	}
	return config
}
