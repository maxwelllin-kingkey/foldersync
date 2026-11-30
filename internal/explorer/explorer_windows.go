//go:build windows

// Package explorer shows the engine's sync state in File Explorer, through
// the Cloud Files API (internal/cloud): each synced folder is a sync root,
// files from other devices appear as placeholders while they download, and
// every file shows whether the other devices have it (a check) or not yet
// (sync arrows).
package explorer

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"streaming-cdn-sync/internal/cloud"
	"streaming-cdn-sync/internal/engine"
	"streaming-cdn-sync/internal/index"
)

// Explorer implements engine.Shell.
type Explorer struct {
	Provider string // the app's name, in sync root ids and File Explorer's navigation pane
	Icon     string // "C:\\path\\app.exe,0"
	Version  string
	Logger   *slog.Logger
	// LowLevel registers sync roots with the Cloud Files API alone (tests):
	// placeholders and in-sync work the same, File Explorer shows no status,
	// and nothing is added to the system's list of storage providers.
	LowLevel bool
}

// Available: this Windows can show sync state (Windows 10 1809 and later).
func Available() bool { return cloud.Available() }

func (x *Explorer) log() *slog.Logger {
	if x.Logger == nil {
		return slog.Default()
	}
	return x.Logger
}

// RootID is the sync root id of a folder (one per synced folder).
func (x *Explorer) RootID(folder engine.FolderConfig) (string, error) {
	return cloud.SyncRootID(x.Provider, folder.ID)
}

func (x *Explorer) Prepare(folder engine.FolderConfig) error {
	if x.LowLevel {
		return cloud.Register(folder.Path, x.Provider, x.Version)
	}
	id, err := x.RootID(folder)
	if err != nil {
		return err
	}
	return cloud.RegisterShell(cloud.RootInfo{
		ID: id, Path: folder.Path, DisplayName: x.Provider + " - " + folder.Name, Icon: x.Icon, Version: x.Version,
	})
}

func (x *Explorer) Coming(config engine.FolderConfig, full string, size int64, modified time.Time) {
	if _, err := os.Lstat(full); err == nil {
		return // something is there already (the file itself, or its placeholder)
	}
	dir := filepath.Dir(full)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	if err := cloud.CreatePlaceholder(dir, filepath.Base(full), size, modified, []byte(filepath.Base(full))); err != nil {
		x.log().Debug("placeholder failed", "path", full, "err", err)
	}
	// Something is on its way into these folders: they show as syncing too.
	x.folders(config.Path, dir, false)
}

func (x *Explorer) Gone(_ engine.FolderConfig, full string) {
	if state, err := cloud.StateOf(full); err == nil && state.Placeholder && state.Dehydrated {
		_ = os.Remove(full)
	}
}

func (x *Explorer) Synced(config engine.FolderConfig, full string, synced bool) {
	x.mark(full, synced)
	// A folder shows synced once nothing in it is on its way; syncing while something is.
	x.folders(config.Path, filepath.Dir(full), synced)
}

func (x *Explorer) mark(full string, synced bool) {
	state, err := cloud.StateOf(full)
	if err != nil {
		return
	}
	if !state.Placeholder {
		err = cloud.Convert(full, synced)
	} else if state.InSync != synced {
		err = cloud.SetInSync(full, synced)
	}
	if err != nil {
		x.log().Debug("sync state not shown", "path", full, "err", err)
	}
}

// folders marks dir and the folders above it, up to the synced folder
// itself: not synced at once, synced only when no file under it is still
// marked otherwise.
func (x *Explorer) folders(root, dir string, synced bool) {
	root = filepath.Clean(root)
	for dir = filepath.Clean(dir); len(dir) >= len(root); dir = filepath.Dir(dir) {
		if synced && !allSynced(dir) {
			return
		}
		x.mark(dir, synced)
		if dir == root {
			return
		}
	}
}

// allSynced: every file and folder directly in dir shows as synced.
func allSynced(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if index.Ignored(entry.Name()) || strings.HasPrefix(entry.Name(), ".drop-sync") {
			continue // never synced, so never marked: it does not hold its folder back
		}
		state, err := cloud.StateOf(filepath.Join(dir, entry.Name()))
		if err != nil || !state.Placeholder || !state.InSync {
			return false
		}
	}
	return true
}

// Remove unregisters a folder's sync root (when the folder stops syncing or the app is removed).
func (x *Explorer) Remove(folder engine.FolderConfig) error {
	if x.LowLevel {
		return cloud.Unregister(folder.Path)
	}
	id, err := x.RootID(folder)
	if err != nil {
		return err
	}
	return cloud.UnregisterShell(id)
}
