package app

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"streaming-cdn-sync/internal/engine"
	"streaming-cdn-sync/internal/index"
	"streaming-cdn-sync/internal/lang"
	"streaming-cdn-sync/internal/product"
)

// errLeftBehind: a folder was copied to its new place, but some files at the
// old one could not be removed (in use). The move counts; the rest stays.
var errLeftBehind = errors.New("left behind")

// MoveState is the move of the received folders to a new place, while it
// runs and after (State.Moving).
type MoveState struct {
	To     string        `json:"to"`
	Done   int           `json:"done"`
	Total  int           `json:"total"`
	Active bool          `json:"active"`
	Error  *lang.Message `json:"error,omitempty"`
}

// errMoving: a settings change while the received folders are being moved.
var errMoving = lang.Error("err_moving")

// CheckAcceptRoot says whether target can hold the folders other computers
// share: not a system folder, not inside (or holding) a folder this device
// syncs of its own, another room's folder, or the app's data. A drive's root
// is taken as a folder in it (D:\ → D:\FolderSync).
func CheckAcceptRoot(target string, config Config, appDir string) (string, error) {
	target = filepath.Clean(strings.TrimSpace(target))
	if target == "" || target == "." || !filepath.IsAbs(target) {
		return "", lang.Error("err_pick_one_folder")
	}
	if filepath.Dir(target) == target {
		target = filepath.Join(target, product.FolderName)
	}
	for _, system := range []string{os.Getenv("SystemRoot"), os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramData"), os.Getenv("LOCALAPPDATA"), os.Getenv("APPDATA")} {
		if system != "" && overlaps(system, target) {
			return "", lang.Error("err_system_store")
		}
	}
	for _, folder := range config.Folders {
		received := config.AcceptRoot != "" && within(config.AcceptRoot, folder.Path)
		if received && within(folder.Path, target) || !received && overlaps(folder.Path, target) {
			return "", lang.Error("err_place_overlaps", folder.Name)
		}
	}
	for room, folders := range config.RoomFolders {
		if room == config.Room {
			continue
		}
		for _, folder := range folders {
			if overlaps(folder.Path, target) {
				return "", lang.Error("err_place_other_room", room, folder.Name)
			}
		}
	}
	if appDir != "" && overlaps(appDir, target) {
		return "", lang.Error("err_app_store")
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return "", lang.Error("err_cannot_create", err)
	}
	return target, nil
}

// ReceivedFolders are the folders other computers share, kept under the accept root.
func ReceivedFolders(config Config) []engine.FolderConfig {
	var list []engine.FolderConfig
	for _, folder := range config.Folders {
		if config.AcceptRoot != "" && within(config.AcceptRoot, folder.Path) {
			list = append(list, folder)
		}
	}
	return list
}

// SameDrive: a and b are on one volume (a move between them is a rename).
func SameDrive(a, b string) bool {
	return strings.EqualFold(filepath.VolumeName(realPath(a)), filepath.VolumeName(realPath(b)))
}

// FolderSize is the bytes under path (files the app would move).
func FolderSize(path string) int64 {
	var total int64
	_ = filepath.WalkDir(path, func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			if info, err := entry.Info(); err == nil && !index.PlaceholderOnly(info) {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

// SetAcceptRoot puts the folders other computers share in target from now
// on. With move, the ones already received go there too: sync stops, each
// folder moves (a rename on the same drive, else copied and then removed),
// and sync starts again; meanwhile State.Moving says how far it is. forget
// takes a folder's File Explorer registration away before it moves.
func (r *Runner) SetAcceptRoot(target string, move bool, forget func(engine.FolderConfig)) error {
	r.mu.Lock()
	if r.moving != nil && r.moving.Active {
		r.mu.Unlock()
		return errMoving
	}
	target, err := CheckAcceptRoot(target, *r.config, r.dir)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	old := r.config.AcceptRoot
	if samePath(old, target) {
		r.mu.Unlock()
		return nil
	}
	received := ReceivedFolders(*r.config)
	if !move || len(received) == 0 {
		defer r.mu.Unlock()
		next := r.config.clone()
		next.AcceptRoot = target
		if err := next.Save(r.dir); err != nil {
			return err
		}
		r.stopLocked()
		r.releaseReceived()
		r.config = next
		r.moving = nil
		if r.started {
			r.startLocked()
		}
		return nil
	}
	r.moving = &MoveState{To: target, Total: len(received), Active: true}
	r.stopLocked()
	r.releaseReceived() // the folders leave File Explorer's entry before they move
	r.mu.Unlock()
	go r.moveReceived(old, target, received, forget)
	return nil
}

// receivedShell is a Shell that shows the received folders as one entry
// (internal/explorer on Windows).
type receivedShell interface {
	SetReceived(root string)
	ReleaseReceived()
}

func (r *Runner) releaseReceived() {
	if shell, ok := r.shell.(receivedShell); ok {
		shell.ReleaseReceived()
	}
}

func (r *Runner) moveReceived(old, target string, received []engine.FolderConfig, forget func(engine.FolderConfig)) {
	moved := map[string]string{}
	var failure *lang.Message
	stopped := false
	for _, folder := range received {
		relative, err := filepath.Rel(old, folder.Path)
		if err != nil || relative == "." || strings.HasPrefix(relative, "..") {
			relative = filepath.Base(folder.Path)
		}
		destination := freePlace(filepath.Join(target, relative))
		if forget != nil {
			forget(folder)
		}
		r.logger.Info("moving a received folder", "folder", folder.Name, "from", folder.Path, "to", destination)
		err = moveTree(folder.Path, destination)
		if errors.Is(err, errLeftBehind) {
			r.logger.Warn("a moved folder left files at the old place", "folder", folder.Name, "err", err)
			failure = &lang.Message{Key: "err_left_behind", Values: []any{folder.Name, folder.Path}}
			err = nil
		}
		if err != nil {
			r.logger.Warn("moving a received folder failed", "folder", folder.Name, "err", err)
			failure = &lang.Message{Key: "err_not_moved", Values: []any{folder.Name, err}}
			stopped = true
			break
		}
		moved[folder.ID] = destination
		r.mu.Lock()
		r.moving.Done++
		r.mu.Unlock()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	next := r.config.clone()
	if !stopped || len(moved) > 0 {
		next.AcceptRoot = target // nothing moved after all: the place stays as it was
	}
	for index := range next.Folders {
		if path, ok := moved[next.Folders[index].ID]; ok {
			next.Folders[index].Path = path
		}
	}
	if err := next.Save(r.dir); err != nil && failure == nil {
		failure = &lang.Message{Key: "{0}", Values: []any{err}}
	}
	r.config = next
	r.moving.Active = false
	if failure != nil {
		r.moving.Error = failure
	}
	if r.started {
		r.startLocked()
	}
}

// freePlace is path, or "path (2)"… if something non-empty is there.
func freePlace(path string) string {
	candidate := path
	for n := 2; ; n++ {
		entries, err := os.ReadDir(candidate)
		if os.IsNotExist(err) || err == nil && len(entries) == 0 {
			return candidate
		}
		candidate = fmt.Sprintf("%s (%d)", path, n)
	}
}

// moveTree moves a folder: a rename if it can, else a copy of every file
// (times kept; a file still only announced, a placeholder, is left: it
// comes again) and then the old folder removed. A failed copy is undone and
// the folder stays where it was.
func moveTree(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(to); err == nil {
		_ = os.Remove(to) // freePlace: missing or empty
	}
	if err := os.Rename(from, to); err == nil {
		return nil
	}
	err := filepath.WalkDir(from, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		destination := filepath.Join(to, relative)
		switch {
		case entry.IsDir():
			return os.MkdirAll(destination, 0o755)
		case !entry.Type().IsRegular():
			return nil // a link or junction: not synced, not moved
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if index.PlaceholderOnly(info) {
			return nil
		}
		return copyFileTimes(path, destination, info)
	})
	if err != nil {
		_ = os.RemoveAll(to)
		return err
	}
	if err := os.RemoveAll(from); err != nil {
		return fmt.Errorf("%w: %v", errLeftBehind, err)
	}
	return nil
}

func copyFileTimes(from, to string, info fs.FileInfo) error {
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(target, source); err != nil {
		target.Close()
		return err
	}
	if err := target.Close(); err != nil {
		return err
	}
	return os.Chtimes(to, info.ModTime(), info.ModTime())
}
