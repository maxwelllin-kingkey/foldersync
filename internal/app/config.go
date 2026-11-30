// Package app is the desktop app around the sync engine: its settings,
// running the engine for them, and the settings page.
package app

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"streaming-cdn-sync/internal/engine"
	"streaming-cdn-sync/internal/product"
)

// DefaultOrigin is the service that introduces the devices to each other.
const DefaultOrigin = "https://streaming-cdn.ewin888.com"

// Config is the app's settings, kept in the app data folder.
type Config struct {
	Origin     string                `json:"origin"`
	Room       string                `json:"room"`
	DeviceID   string                `json:"deviceId"`
	DeviceName string                `json:"deviceName"`
	Key        string                `json:"key"`
	Folders    []engine.FolderConfig `json:"folders"`
	// AcceptRoot is where folders other devices share are kept.
	AcceptRoot string `json:"acceptRoot"`
	// Shares are the share links: a few files of the synced folders, each
	// link a room of its own that this device serves them in.
	Shares []Share `json:"shares,omitempty"`
	// Storage is the user's own S3-compatible storage (nil: none).
	Storage *Storage `json:"storage,omitempty"`
}

// Share is one share link.
type Share struct {
	// ID is the link's room code (ShareCodeLength characters: not guessable).
	ID   string `json:"id"`
	Name string `json:"name"`
	// Access: engine.AccessRead (download only) or engine.AccessEdit (new versions too).
	Access string      `json:"access"`
	Files  []ShareFile `json:"files"`
	// Created / Expires: Unix milliseconds; Expires 0 never.
	Created int64 `json:"created"`
	Expires int64 `json:"expires,omitempty"`
}

// ShareFile is one shared file: which synced folder, and where in it.
type ShareFile struct {
	FolderID string `json:"folderId"`
	Path     string `json:"path"`
}

// MaxShares / MaxShareFiles keep what one device serves in hand.
const (
	MaxShares       = 50
	MaxShareFiles   = 200
	ShareCodeLength = 20
)

// NewShareCode makes a share link's room code, long enough that nobody finds it by guessing.
func NewShareCode() string { return roomCode(ShareCodeLength) }

// DataDir is %LOCALAPPDATA%\<app>: settings, indexes, trash. A profile
// (FOLDERSYNC_PROFILE, for running two copies on one machine in tests)
// gets a folder of its own.
func DataDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base, _ = os.UserConfigDir()
	}
	name := product.AppDataName
	if profile := Profile(); profile != "" {
		name += "-" + profile
	}
	return filepath.Join(base, name)
}

// Profile is the test profile this copy runs as ("" normally).
func Profile() string {
	profile := os.Getenv("FOLDERSYNC_PROFILE")
	for _, r := range profile {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			return ""
		}
	}
	return profile
}

func randomText(bytes int) string {
	raw := make([]byte, bytes)
	_, _ = rand.Read(raw)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// NewFolderID names a newly shared folder.
func NewFolderID() string { return randomText(12) }

const roomAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"

// NewRoomCode makes a 10-character room code (PCP/1 §4.1: no i, l, o, 0, 1).
func NewRoomCode() string { return roomCode(10) }

func roomCode(length int) string {
	code := make([]byte, 0, length)
	raw := make([]byte, 1)
	for len(code) < length {
		_, _ = rand.Read(raw)
		// 248 = 8 × 31: dropping the rest keeps every letter equally likely.
		if int(raw[0]) < 248 {
			code = append(code, roomAlphabet[int(raw[0])%len(roomAlphabet)])
		}
	}
	return string(code)
}

// ValidRoom: 8–32 lowercase letters and digits.
func ValidRoom(room string) bool {
	if len(room) < 8 || len(room) > 32 {
		return false
	}
	for _, r := range room {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

// LoadConfig reads the settings in dir, filling in what a first start needs.
func LoadConfig(dir string) (*Config, error) {
	config := &Config{}
	data, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		if err := json.Unmarshal(data, config); err != nil {
			return nil, err
		}
	}
	changed := false
	if config.Origin == "" {
		config.Origin, changed = DefaultOrigin, true
	}
	if config.DeviceID == "" {
		config.DeviceID, changed = randomText(12), true
	}
	if config.Key == "" {
		config.Key, changed = randomText(24), true
	}
	if config.DeviceName == "" {
		name, _ := os.Hostname()
		if name == "" {
			name = "PC"
		}
		config.DeviceName, changed = strings.TrimSpace(name), true
	}
	if config.AcceptRoot == "" {
		home, _ := os.UserHomeDir()
		config.AcceptRoot, changed = filepath.Join(home, product.FolderName), true
	}
	if changed {
		if err := config.Save(dir); err != nil {
			return nil, err
		}
	}
	return config, nil
}

// Save writes the settings atomically.
func (c *Config) Save(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	file := filepath.Join(dir, "config.json")
	if err := os.WriteFile(file+".tmp", data, 0o600); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

func (c *Config) clone() *Config {
	copied := *c
	copied.Folders = append([]engine.FolderConfig(nil), c.Folders...)
	if c.Storage != nil {
		storage := *c.Storage
		copied.Storage = &storage
	}
	copied.Shares = make([]Share, len(c.Shares))
	for i, share := range c.Shares {
		share.Files = append([]ShareFile(nil), share.Files...)
		copied.Shares[i] = share
	}
	return &copied
}
