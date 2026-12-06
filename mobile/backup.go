package foldersync

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"streaming-cdn-sync/internal/engine"
	"streaming-cdn-sync/internal/index"
)

// backupShell learns from the engine which photos another device has
// exactly as they are here (engine.Shell.Synced), and keeps that, so the app
// can say how many photos are backed up across its many short runs.
type backupShell struct {
	mu   sync.Mutex
	file string
	// backed: a photo's full path → its size and time when another device had it.
	backed    map[string]string
	delivered []string
	// complete: the folders show every photo the phone has (Android with
	// access to all photos), so one no longer there was deleted and is
	// forgotten. Not with access to some photos only, nor on iOS, where a
	// photo is copied out only to be sent.
	complete bool
	dirty    bool
	timer    *time.Timer

	cached   progress
	cachedAt time.Time
	cacheKey string

	// Watching for a run that is stuck (see shouldRecheck).
	stuckSince  time.Time
	stuckBacked int
	stuckServed int64
	recheckedAt time.Time
}

// A run is stuck after stuckAfter; the computers are asked again at most every recheckEvery.
var stuckAfter, recheckEvery = time.Minute, 6 * time.Hour

// progress is the photo backup's progress.
type progress struct {
	// Files: photos (and videos) on the phone; Backed: those another device
	// has in full; Pending: the rest (PendingBytes their size).
	Files        int   `json:"files"`
	Backed       int   `json:"backed"`
	Pending      int   `json:"pending"`
	PendingBytes int64 `json:"pendingBytes"`
}

func openBackup(file string) *backupShell {
	b := &backupShell{file: file, backed: map[string]string{}}
	if data, err := os.ReadFile(file); err == nil {
		_ = json.Unmarshal(data, &b.backed)
	}
	if data, err := os.ReadFile(b.recheckFile()); err == nil {
		_ = b.recheckedAt.UnmarshalText(data)
	}
	return b
}

func (b *backupShell) recheckFile() string {
	return filepath.Join(filepath.Dir(b.file), "rechecked-at")
}

// shouldRecheck: photos wait while a computer is connected, yet for a while
// nothing is sent and none is confirmed. The computers may well have them
// (this phone lost count: it was ended before it saved, or an earlier
// version forgot), and only tell what changed since the last exchange: so
// their whole index is asked for again, at most every few hours.
func (b *backupShell) shouldRecheck(now progress, connected bool, served int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	at := time.Now()
	if !connected || now.Pending == 0 || b.stuckSince.IsZero() || now.Backed != b.stuckBacked || served != b.stuckServed {
		b.stuckSince, b.stuckBacked, b.stuckServed = at, now.Backed, served
		return false
	}
	if at.Sub(b.stuckSince) < stuckAfter || at.Sub(b.recheckedAt) < recheckEvery {
		return false
	}
	b.recheckedAt, b.stuckSince = at, at
	if data, err := at.MarshalText(); err == nil {
		_ = os.WriteFile(b.recheckFile(), data, 0o600)
	}
	return true
}

func signature(info fs.FileInfo) string {
	return strconv.FormatInt(info.Size(), 10) + ":" + strconv.FormatInt(info.ModTime().UnixNano(), 10)
}

func (b *backupShell) Prepare(engine.FolderConfig) error                    { return nil }
func (b *backupShell) Coming(engine.FolderConfig, string, int64, time.Time) {}
func (b *backupShell) Gone(engine.FolderConfig, string)                     {}

// Synced: another device has the file as it is here (true), or it changed here (false).
func (b *backupShell) Synced(folder engine.FolderConfig, full string, synced bool) {
	if folder.Access != engine.AccessSend {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !synced {
		if _, ok := b.backed[full]; ok {
			delete(b.backed, full)
			b.changedLocked()
		}
		return
	}
	info, err := os.Stat(full)
	if err != nil {
		return
	}
	if b.backed[full] == signature(info) {
		return
	}
	b.backed[full] = signature(info)
	// Kept for Delivered (iOS asks every few seconds; Android never does: a cap).
	if len(b.delivered) >= 4096 {
		b.delivered = append(b.delivered[:0], b.delivered[2048:]...)
	}
	b.delivered = append(b.delivered, full)
	b.changedLocked()
}

// changedLocked saves soon: a burst of confirmations is one write.
func (b *backupShell) changedLocked() {
	b.dirty = true
	b.cachedAt = time.Time{}
	if b.timer == nil {
		b.timer = time.AfterFunc(2*time.Second, b.save)
	}
}

func (b *backupShell) save() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.timer = nil
	if !b.dirty {
		return
	}
	data, err := json.Marshal(b.backed)
	if err != nil {
		return
	}
	if os.WriteFile(b.file+".tmp", data, 0o600) == nil && os.Rename(b.file+".tmp", b.file) == nil {
		b.dirty = false
	}
}

func (b *backupShell) setComplete(on bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.complete = on
}

func (b *backupShell) takeDelivered() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.delivered
	b.delivered = nil
	if out == nil {
		out = []string{}
	}
	return out
}

// progress counts the photo folders' files against what is backed up
// (at most every few seconds: a phone may hold tens of thousands of photos).
// Files no longer on the phone are forgotten (when the folders show them all).
func (b *backupShell) progress(folders []engine.FolderConfig) progress {
	key := ""
	for _, folder := range folders {
		key += folder.Path + "\x00"
	}
	b.mu.Lock()
	if key == b.cacheKey && time.Since(b.cachedAt) < 3*time.Second {
		defer b.mu.Unlock()
		return b.cached
	}
	b.mu.Unlock()

	present := map[string]string{}
	complete := true
	var walked []string
	for _, folder := range folders {
		root := folder.Path
		walked = append(walked, filepath.Clean(root)+string(filepath.Separator))
		err := filepath.WalkDir(root, func(full string, entry fs.DirEntry, err error) error {
			if err != nil {
				if full == root {
					return err
				}
				return nil
			}
			if strings.HasPrefix(entry.Name(), ".") && full != root {
				if entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if entry.IsDir() || !entry.Type().IsRegular() || index.Ignored(entry.Name()) {
				return nil
			}
			if info, err := entry.Info(); err == nil {
				present[full] = signature(info)
			}
			return nil
		})
		if err != nil {
			complete = false
		}
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	var out progress
	for full, sig := range present {
		out.Files++
		if b.backed[full] == sig {
			out.Backed++
			continue
		}
		out.Pending++
		if size, _, ok := strings.Cut(sig, ":"); ok {
			n, _ := strconv.ParseInt(size, 10, 64)
			out.PendingBytes += n
		}
	}
	if complete && b.complete {
		// Only in the folders backed up now: a folder turned off and on
		// again keeps its count.
		for full := range b.backed {
			if _, ok := present[full]; !ok && under(full, walked) {
				delete(b.backed, full)
				b.dirty = true
			}
		}
		if b.dirty && b.timer == nil {
			b.timer = time.AfterFunc(2*time.Second, b.save)
		}
	}
	b.cached, b.cachedAt, b.cacheKey = out, time.Now(), key
	return out
}

func under(full string, roots []string) bool {
	for _, root := range roots {
		if strings.HasPrefix(full, root) {
			return true
		}
	}
	return false
}
