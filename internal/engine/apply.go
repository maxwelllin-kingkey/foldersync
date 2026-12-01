package engine

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"streaming-cdn-sync/internal/index"
)

// applyRemote takes another device's entry: decide (index.Decide), then
// make it so on disk. Nothing is overwritten or deleted unless the file on
// disk is still what this device last indexed: a local edit made meanwhile
// is indexed by the scanner and meets the remote change as a conflict.
func (e *Engine) applyRemote(folder *folderState, remote index.Entry) {
	if !folder.takes(remote) {
		return // a share link's folder: not something its members may change
	}
	local := folder.index.Get(remote.Path)
	var localEntry *index.Entry
	if local != nil {
		entry := local.Entry
		localEntry = &entry
	}
	decision := index.Decide(localEntry, remote)
	e.logger.Debug("remote entry", "folder", folder.config.Name, "path", remote.Path, "deleted", remote.Deleted, "action", int(decision.Action), "remote", remote.Version, "local", versionOf(local))
	switch decision.Action {
	case index.Keep:
		return
	case index.MergeOnly:
		if local == nil {
			folder.index.Put(decision.Winner, 0) // a deletion we never had the file for
		} else {
			kept := local.Entry
			kept.Version = decision.Version
			folder.index.Put(kept, local.LocalMtime)
		}
		e.changedFolder(folder.config.ID)
	case index.Take:
		// Deletions go through the same queue as downloads: a file another
		// program (or a local copy for a rename) holds open cannot be moved
		// right now, and the queue tries again until it can.
		e.transfers.want(folder, decision.Winner)
	case index.Conflict:
		if decision.CopyOurs {
			// Ours loses the path: move it aside as the conflict copy, then fetch theirs.
			if !e.unchangedOnDisk(folder, local) {
				return // edited meanwhile; the next exchange decides again
			}
			from := e.fullPath(folder, local.Path)
			to := e.fullPath(folder, decision.Copy.Path)
			folder.index.Allow(decision.Copy.Path)
			folder.index.SetBusy(local.Path, true)
			if err := os.MkdirAll(filepath.Dir(to), 0o755); err == nil && os.Rename(from, to) == nil {
				info, _ := os.Stat(to)
				mtime := int64(0)
				if info != nil {
					mtime = info.ModTime().UnixMilli()
				}
				folder.index.Put(decision.Copy, mtime)
				e.changedFolder(folder.config.ID)
				e.transfers.wantBusy(folder, decision.Winner)
			} else {
				folder.index.SetBusy(local.Path, false)
			}
			return
		}
		// Ours keeps the path with the merged version; theirs arrives as the copy.
		kept := local.Entry
		kept.Version = decision.Version
		folder.index.Put(kept, local.LocalMtime)
		e.changedFolder(folder.config.ID)
		folder.index.Allow(decision.Copy.Path)
		e.transfers.want(folder, decision.Copy)
	}
}

// unchangedOnDisk: the file is what the index says (same size and time as when indexed).
func (e *Engine) unchangedOnDisk(folder *folderState, record *index.Record) bool {
	if record == nil {
		return false
	}
	info, err := os.Stat(e.fullPath(folder, record.Path))
	return err == nil && info.Size() == record.Size && info.ModTime().UnixMilli() == record.LocalMtime
}

// deleteLocal carries out another device's deletion: the file moves to this
// device's trash (kept for a while, never removed outright), and only if it
// is still what was indexed. An error means "try again" (the file is in
// use); a file edited here meanwhile is left alone, and its edit wins once
// the scanner indexes it.
func (e *Engine) deleteLocal(folder *folderState, tombstone index.Entry) error {
	local := folder.index.Get(tombstone.Path)
	if local != nil && !local.Deleted {
		if index.Compare(local.Version, tombstone.Version) != index.Older {
			return nil // something newer is here now: the deletion no longer applies
		}
		full := e.fullPath(folder, local.Path)
		if _, err := os.Stat(full); err == nil {
			if !e.unchangedOnDisk(folder, local) {
				return nil
			}
			trash := filepath.Join(e.config.StateDir, "trash", folder.config.ID, time.Now().Format("20060102-150405"), filepath.FromSlash(local.Path))
			if err := os.MkdirAll(filepath.Dir(trash), 0o755); err != nil {
				return err
			}
			folder.index.SetBusy(local.Path, true)
			err := moveToTrash(full, trash)
			folder.index.SetBusy(local.Path, false)
			if err != nil {
				return err
			}
			removeEmptyParents(folder.config.Path, filepath.Dir(full))
		}
	}
	folder.index.Put(tombstone, 0)
	e.changedFolder(folder.config.ID)
	return nil
}

// moveToTrash moves a deleted file into this device's trash. The trash sits
// with the app's data, often on another drive than the synced folder, where
// a rename cannot go: the file is then copied (time kept) and removed.
func moveToTrash(full, trash string) error {
	err := os.Rename(full, trash)
	if err == nil || !errors.Is(err, errNotSameDevice) {
		return err
	}
	info, statErr := os.Stat(full)
	if statErr != nil {
		return statErr
	}
	if err := copyFile(full, trash); err != nil {
		_ = os.Remove(trash)
		return err
	}
	_ = os.Chtimes(trash, info.ModTime(), info.ModTime())
	if err := os.Remove(full); err != nil {
		_ = os.Remove(trash) // in use: tried again later, and not kept twice
		return err
	}
	return nil
}

func (e *Engine) fullPath(folder *folderState, relative string) string {
	return filepath.Join(folder.config.Path, filepath.FromSlash(relative))
}

// removeEmptyParents removes directories left empty by a deletion, up to the folder itself.
func removeEmptyParents(root, dir string) {
	root = filepath.Clean(root)
	for dir = filepath.Clean(dir); dir != root && len(dir) > len(root); dir = filepath.Dir(dir) {
		if !isEmptyDir(dir) || os.Remove(dir) != nil {
			return
		}
	}
}

func versionOf(record *index.Record) index.Version {
	if record == nil {
		return nil
	}
	return record.Version
}
