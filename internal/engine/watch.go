package engine

import (
	"context"
	"os"
	"reflect"
	"time"

	"streaming-cdn-sync/internal/index"
	"streaming-cdn-sync/internal/watch"
)

// startFolder scans the folder once, then follows the watcher: each batch is
// checked path by path; a path still being written is checked again after
// the settle time; a dropped batch or the periodic timer runs a full scan.
func (e *Engine) startFolder(ctx context.Context, state *folderState) {
	if err := e.config.Shell.Prepare(state.config); err != nil {
		e.logger.Warn("showing sync state in File Explorer failed; syncing without it", "folder", state.config.Name, "err", err)
	}
	e.loops.Go(func() {
		// Watch first, then scan: a change made between a scan and the start
		// of watching would otherwise go unseen until the next full scan.
		batches, err := watch.Watch(ctx, state.config.Path)
		if err != nil {
			e.logger.Warn("watching a folder failed; scanning every minute instead", "folder", state.config.Name, "err", err)
		}
		time.Sleep(watch.Quiet)
		e.fullScan(state)
		every := e.config.FullScanEvery
		if err != nil {
			every = time.Minute
		}
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				e.fullScan(state)
			case batch, ok := <-batches:
				if !ok {
					batches = nil
					continue
				}
				if batch.Rescan {
					e.fullScan(state)
					continue
				}
				e.checkPaths(state, batch.Paths)
			}
		}
	})
}

// rootMissing: the folder itself is gone (a drive taken out, the folder
// deleted or moved away). Its files are then not taken as deleted, one by
// one, on every other device: nothing is scanned until it is back.
func (e *Engine) rootMissing(state *folderState) bool {
	if info, err := os.Stat(state.config.Path); err == nil && info.IsDir() {
		return false
	}
	e.logger.Warn("the folder is missing; not scanned", "folder", state.config.Name)
	return true
}

func (e *Engine) fullScan(state *folderState) {
	if e.rootMissing(state) {
		return
	}
	result, err := state.index.Scan(state.config.Path, e.config.DeviceID, e.config.DeviceName, e.config.Settle)
	if err != nil {
		e.logger.Warn("scan failed", "folder", state.config.Name, "err", err)
	}
	e.afterScan(state, result, nil)
	if result.Unsettled > 0 {
		e.scheduleFull(state)
	}
}

func (e *Engine) checkPaths(state *folderState, paths []string) {
	if e.rootMissing(state) {
		return
	}
	result := state.index.ScanPaths(state.config.Path, paths, e.config.DeviceID, e.config.DeviceName, e.config.Settle)
	e.afterScan(state, result, paths)
}

func (e *Engine) afterScan(state *folderState, result index.ScanResult, paths []string) {
	for _, changed := range result.Changed {
		e.logger.Debug("local change", "folder", state.config.Name, "path", changed.Path, "deleted", changed.Deleted, "version", changed.Version)
		if !changed.Deleted {
			// Changed here: syncing until another device confirms it has it.
			e.config.Shell.Synced(state.config, e.fullPath(state, changed.Path), false)
		}
	}
	if paths != nil {
		e.logger.Debug("checked", "paths", paths, "unsettled", result.Unsettled)
	}
	if len(result.Changed) > 0 {
		e.changedFolder(state.config.ID)
		e.transfers.kick()
	}
	if result.Unsettled > 0 && paths != nil {
		state.mu.Lock()
		for _, path := range paths {
			state.recheck[path] = true
		}
		if state.timer == nil {
			state.timer = time.AfterFunc(e.config.Settle+100*time.Millisecond, func() {
				state.mu.Lock()
				recheck := make([]string, 0, len(state.recheck))
				for path := range state.recheck {
					recheck = append(recheck, path)
				}
				state.recheck = map[string]bool{}
				state.timer = nil
				state.mu.Unlock()
				e.checkPaths(state, recheck)
			})
		}
		state.mu.Unlock()
	}
	e.announceIncoming(state)
}

// scheduleFull runs another full scan once the settle time has passed (a
// full scan's unsettled files are not tied to watcher paths).
func (e *Engine) scheduleFull(state *folderState) {
	time.AfterFunc(e.config.Settle+100*time.Millisecond, func() { e.fullScan(state) })
}

// announceIncoming tells the other devices which files are still on their
// way in here, so they can show them at once (with a syncing mark).
func (e *Engine) announceIncoming(state *folderState) {
	incoming := state.index.Incoming()
	if len(incoming) > 1000 {
		incoming = incoming[:1000]
	}
	state.mu.Lock()
	same := reflect.DeepEqual(incoming, state.lastSent) || (len(incoming) == 0 && len(state.lastSent) == 0)
	state.lastSent = incoming
	state.mu.Unlock()
	if same {
		return
	}
	for _, peer := range e.syncPeers() {
		if peer.folders[state.config.ID] {
			_ = peer.peer.SendControl(syncIncoming{T: "sync-incoming", FolderID: state.config.ID, Files: incoming})
		}
	}
}
