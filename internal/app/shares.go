package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"streaming-cdn-sync/internal/engine"
	"streaming-cdn-sync/internal/room"
)

// A share link runs as an engine of its own, in a room of its own (the
// link's code): its folders are the synced folders the files are in,
// limited to those files, with the link's access. The web page opens the
// room like any other; this device serves the files and, for an edit link,
// takes new versions of them, which the device's own sync then carries to
// its other computers.

type shareRun struct {
	signature string
	engine    *engine.Engine
	cancel    context.CancelFunc
	done      chan struct{}
}

// ShareState is a share link as the settings page shows it.
type ShareState struct {
	Share
	Link     string   `json:"link"`
	Expired  bool     `json:"expired"`
	Missing  []string `json:"missing,omitempty"`
	Visitors int      `json:"visitors"`
}

func (s Share) expired(now time.Time) bool {
	return s.Expires != 0 && now.UnixMilli() >= s.Expires
}

// shareFolderID names a share link's folder for one synced folder.
func shareFolderID(shareID, folderID string) string {
	sum := sha256.Sum256([]byte(shareID + "/" + folderID))
	return "sh" + hex.EncodeToString(sum[:10])
}

// shareFolders: the share's files grouped by synced folder (in the order
// first named), each group one limited folder. Files of a folder no
// longer synced are left out.
func shareFolders(share Share, synced []engine.FolderConfig) []engine.FolderConfig {
	byID := map[string]engine.FolderConfig{}
	for _, folder := range synced {
		byID[folder.ID] = folder
	}
	var list []engine.FolderConfig
	index := map[string]int{}
	for _, file := range share.Files {
		folder, ok := byID[file.FolderID]
		if !ok {
			continue
		}
		at, seen := index[file.FolderID]
		if !seen {
			at = len(list)
			index[file.FolderID] = at
			list = append(list, engine.FolderConfig{ID: shareFolderID(share.ID, folder.ID), Name: folder.Name, Store: folder.Name, Path: folder.Path, Access: share.Access})
		}
		list[at].Only = append(list[at].Only, file.Path)
	}
	if len(list) == 1 {
		list[0].Name = share.Name
	}
	return list
}

func (r *Runner) shareLink(config *Config, id string) string {
	return strings.TrimRight(config.Origin, "/") + "/foldersync/s/" + id
}

// reconcileSharesLocked runs the share links that should run (and only
// those): a link stopped, edited or expired is stopped, a new one started.
func (r *Runner) reconcileSharesLocked() {
	config := r.config.clone()
	folders := config.Folders
	if r.engine != nil {
		folders = r.engine.Folders()
	}
	now := time.Now()
	wanted := map[string]Share{}
	signatures := map[string]string{}
	for _, share := range config.Shares {
		if share.expired(now) {
			continue
		}
		list := shareFolders(share, folders)
		if len(list) == 0 {
			continue
		}
		encoded, _ := json.Marshal(struct {
			Folders []engine.FolderConfig
			Name    string
			Device  string
		}{list, share.Name, config.DeviceName})
		wanted[share.ID], signatures[share.ID] = share, string(encoded)
	}
	for id, run := range r.shares {
		if signatures[id] != run.signature {
			run.stop()
			delete(r.shares, id)
		}
	}
	for id, share := range wanted {
		if r.shares[id] != nil {
			continue
		}
		if run := r.startShare(config, share, shareFolders(share, folders), signatures[id]); run != nil {
			r.shares[id] = run
		}
	}
}

func (r *Runner) startShare(config *Config, share Share, folders []engine.FolderConfig, signature string) *shareRun {
	logger := r.logger.With("share", share.ID[:6])
	sync, err := engine.New(engine.Config{
		DeviceID: config.DeviceID + "-" + share.ID[:8], DeviceName: config.DeviceName,
		StateDir: filepath.Join(r.dir, "shares", share.ID), Folders: folders,
		Relay: r.relay, Logger: logger, Cloud: r.cloud,
	})
	if err != nil {
		logger.Error("a share link could not start", "err", err)
		return nil
	}
	member := room.New(room.Config{Origin: config.Origin, Room: share.Room(), Name: config.DeviceName, Key: config.Key, Caps: engine.Caps(),
		ForceRelay: os.Getenv("FOLDERSYNC_FORCE_RELAY") != ""}, sync, logger)
	sync.Attach(member)
	ctx, cancel := context.WithCancel(context.Background())
	run := &shareRun{signature: signature, engine: sync, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(run.done)
		_ = sync.Run(ctx)
	}()
	return run
}

func (run *shareRun) stop() {
	run.cancel()
	select {
	case <-run.done:
	case <-time.After(5 * time.Second):
	}
}

func (r *Runner) stopSharesLocked() {
	for id, run := range r.shares {
		run.stop()
		delete(r.shares, id)
	}
}

// watchExpiry stops share links as they expire.
func (r *Runner) watchExpiry() {
	for range time.Tick(time.Minute) {
		r.mu.Lock()
		if r.started {
			r.reconcileSharesLocked()
		}
		r.mu.Unlock()
	}
}

// ChangeShares edits the share links, saves them and runs what changed
// (the room's own sync keeps going).
func (r *Runner) ChangeShares(edit func(*Config) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	next := r.config.clone()
	if err := edit(next); err != nil {
		return err
	}
	if err := next.Save(r.dir); err != nil {
		return err
	}
	kept := map[string]bool{}
	for _, share := range next.Shares {
		kept[share.ID] = true
	}
	r.config = next
	r.reconcileSharesLocked()
	// A link removed for good: its indexes go too.
	if entries, err := os.ReadDir(filepath.Join(r.dir, "shares")); err == nil {
		for _, entry := range entries {
			if !kept[entry.Name()] && r.shares[entry.Name()] == nil {
				_ = os.RemoveAll(filepath.Join(r.dir, "shares", entry.Name()))
			}
		}
	}
	return nil
}

func (r *Runner) sharesStateLocked(config *Config, folders []engine.FolderConfig) []ShareState {
	present := map[string]string{}
	for _, folder := range folders {
		present[folder.ID] = folder.Path
	}
	now := time.Now()
	list := []ShareState{}
	for _, share := range config.Shares {
		state := ShareState{Share: share, Link: r.shareLink(config, share.Room()), Expired: share.expired(now)}
		state.Files = append([]ShareFile(nil), share.Files...)
		for _, file := range share.Files {
			root, ok := present[file.FolderID]
			if !ok {
				state.Missing = append(state.Missing, file.Path)
				continue
			}
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(file.Path))); err != nil {
				state.Missing = append(state.Missing, file.Path)
			}
		}
		if run := r.shares[share.ID]; run != nil {
			state.Visitors = len(run.engine.Status().Devices)
		}
		list = append(list, state)
	}
	return list
}
