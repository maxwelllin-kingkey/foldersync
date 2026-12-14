package foldersync

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"streaming-cdn-sync/internal/app"
	"streaming-cdn-sync/internal/engine"
	"streaming-cdn-sync/internal/index"
)

// Files kept in step with the computers. Besides backing its photos up (one
// way: a photo deleted on a computer stays on the phone), a phone may choose
// files and folders of the room's folders; they are kept in the files root
// (iOS: the app's Documents, shown in the Files app; Android: a folder the
// app's document provider shows in the system's Files), one folder each,
// and synced both ways: a change or a deletion on either side reaches the
// other. Nothing else of those folders comes to the phone. What is put in
// the phone's folder (a new file, a file renamed) is chosen too, and so
// reaches the computers.

var filesRoot string

// choosing: one change of what is chosen at a time (Choose, adoptNew).
var choosing sync.Mutex

// adoptedAt: when adoptNew last looked (it is called with State, often).
var adoptedAt time.Time

const adoptEvery = 3 * time.Second

// SetFilesRoot sets where the chosen files are kept. Call it after Open,
// before Start. The folders already kept follow it (iOS gives an updated
// app a new container path).
func SetFilesRoot(root string) error {
	r, err := current()
	if err != nil {
		return err
	}
	if root == "" {
		return errors.New("no files folder")
	}
	root = filepath.Clean(root)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	mu.Lock()
	filesRoot = root
	mu.Unlock()
	follow := func(list []engine.FolderConfig) bool {
		moved := false
		for i := range list {
			if list[i].Access == "" && filepath.Dir(list[i].Path) != root {
				list[i].Path = filepath.Join(root, filepath.Base(list[i].Path))
				moved = true
			}
		}
		return moved
	}
	config := r.Config()
	for _, folder := range config.Folders {
		if folder.Access == "" {
			pruneTrash(filepath.Join(root, filepath.Base(folder.Path)), trashKept)
		}
	}
	moved := follow(config.Folders)
	for _, list := range config.RoomFolders {
		moved = follow(list) || moved
	}
	if !moved {
		return nil
	}
	return r.Change(func(c *app.Config) error {
		follow(c.Folders)
		for _, list := range c.RoomFolders {
			follow(list)
		}
		return nil
	})
}

// heldFolder is the room folder of that id this phone keeps files of.
func heldFolder(folders []engine.FolderConfig, id string) (engine.FolderConfig, bool) {
	for _, folder := range folders {
		if folder.ID == id && folder.Access == "" && !idle(folder) {
			return folder, true
		}
	}
	return engine.FolderConfig{}, false
}

// nothingChosen is what an idle folder chooses: a name no file has. A room
// folder of which the phone no longer keeps anything, one file left out
// after another (files opened, files added that the computers now have),
// stays synced with nothing chosen rather than leave the sync, which would
// restart it (and drop every connection for a moment).
const nothingChosen = ".foldersync-nothing"

func idle(folder engine.FolderConfig) bool {
	return len(folder.Only) == 1 && folder.Only[0] == nothingChosen
}

// idleFolder is the idle room folder of that id, if there is one.
func idleFolder(folders []engine.FolderConfig, id string) (engine.FolderConfig, bool) {
	for _, folder := range folders {
		if folder.ID == id && folder.Access == "" && idle(folder) {
			return folder, true
		}
	}
	return engine.FolderConfig{}, false
}

// selection is what is chosen of a folder: files, folders ("dir/"), or ""
// for all of it.
type selection map[string]bool

func selectionOf(folder engine.FolderConfig, held bool) selection {
	chosen := selection{}
	if !held {
		return chosen
	}
	if idle(folder) {
		return chosen
	}
	if len(folder.Only) == 0 {
		chosen[""] = true
		return chosen
	}
	for _, path := range folder.Only {
		chosen[path] = true
	}
	return chosen
}

// covers: key (a file, or a folder "dir/") is chosen, itself or by a folder above it.
func (s selection) covers(key string) bool {
	if s[""] || s[key] {
		return true
	}
	return s.ancestor(key) != ""
}

// ancestor is the chosen folder above key ("" if none; the whole folder is s[""]).
func (s selection) ancestor(key string) string {
	for i := 0; i < len(key)-1; i++ {
		if key[i] == '/' && s[key[:i+1]] {
			return key[:i+1]
		}
	}
	return ""
}

// under: something inside the folder prefix (not prefix itself) is chosen.
func (s selection) under(prefix string) bool {
	for path := range s {
		if path != prefix && strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

func (s selection) only() []string {
	if s[""] {
		return nil
	}
	list := make([]string, 0, len(s))
	for path := range s {
		list = append(list, path)
	}
	sort.Strings(list)
	return list
}

// expand replaces the chosen folder from ("" for the whole folder) by what
// it holds, all but target (a file, or a folder "dir/", inside it).
func (s selection) expand(entries []index.Entry, from, target string) {
	children := map[string]bool{}
	for _, entry := range entries {
		rest, ok := strings.CutPrefix(entry.Path, from)
		if !ok {
			continue
		}
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			children[from+rest[:i+1]] = true
		} else {
			children[from+rest] = true
		}
	}
	for child := range children {
		switch {
		case child == target:
		case strings.HasSuffix(child, "/") && strings.HasPrefix(target, child):
			s.expand(entries, child, target)
		default:
			s[child] = true
		}
	}
}

type roomFolderView struct {
	engine.RoomFolder
	// Whole: all of it is kept here; Chosen: how many files and folders of it are.
	Whole  bool   `json:"whole,omitempty"`
	Chosen int    `json:"chosen"`
	Path   string `json:"path,omitempty"`
}

// RoomFolders lists (JSON) the folders of the room, those this phone keeps
// files of first: [{"id","name","devices":[names],"held","whole","chosen","path"}].
// Without a connection, only those it keeps.
func RoomFolders() string {
	r, err := current()
	if err != nil {
		return "[]"
	}
	config := r.Config()
	folders, inbox := config.Folders, inboxID(config.DeviceID)
	var list []engine.RoomFolder
	if sync := r.Sync(); sync != nil {
		list = sync.RoomFolders()
	} else {
		for _, folder := range folders {
			if folder.Access == "" {
				list = append(list, engine.RoomFolder{ID: folder.ID, Name: folder.Name, Devices: []string{}, Held: true})
			}
		}
	}
	out := make([]roomFolderView, 0, len(list))
	for _, item := range list {
		if item.ID == inbox {
			continue // the phone's own (shown with the files it keeps)
		}
		view := roomFolderView{RoomFolder: item}
		folder, held := heldFolder(folders, item.ID)
		view.Held = held
		if held {
			view.Path = folder.Path
			view.Whole = len(folder.Only) == 0
			view.Chosen = len(folder.Only)
		}
		out = append(out, view)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Held && !out[j].Held })
	data, _ := json.Marshal(out)
	return string(data)
}

type browseItem struct {
	Name string `json:"name"`
	// Path: relative, "/"-separated (a folder's without the trailing "/").
	Path string `json:"path"`
	Dir  bool   `json:"dir,omitempty"`
	// Size: the file's, or everything in the folder; Files: the folder's file count.
	Size  int64 `json:"size"`
	Files int   `json:"files,omitempty"`
	Mtime int64 `json:"mtime,omitempty"`
	// Chosen: "all", "some" (a folder of which some is chosen) or "none".
	Chosen string `json:"chosen"`
	// Here: the file is on this phone as on the computers.
	Here bool `json:"here,omitempty"`
}

type browseView struct {
	// Ready: a computer's list of the folder has come (until then, Items may be partial).
	Ready bool `json:"ready"`
	// Online: a device that has the folder is connected.
	Online bool         `json:"online"`
	Held   bool         `json:"held"`
	Whole  bool         `json:"whole"`
	Path   string       `json:"path,omitempty"`
	Items  []browseItem `json:"items"`
}

// Browse lists (JSON, see browseView) one level of a room folder as the
// computers have it, dir ("" the top, or "a/b") with what is chosen of it.
// Call it again every few seconds while it is shown: the list fills in as
// the computers answer.
func Browse(folderID, dir string) string {
	view := browseView{Items: []browseItem{}}
	r, err := current()
	if err != nil {
		data, _ := json.Marshal(view)
		return string(data)
	}
	folder, held := heldFolder(r.Config().Folders, folderID)
	chosen := selectionOf(folder, held)
	view.Held, view.Whole = held, held && chosen[""]
	if held {
		view.Path = folder.Path
	}
	sync := r.Sync()
	if sync == nil {
		data, _ := json.Marshal(view)
		return string(data)
	}
	for _, item := range sync.RoomFolders() {
		if item.ID == folderID {
			view.Online = len(item.Devices) > 0
		}
	}
	entries, ready := sync.Browse(folderID)
	view.Ready = ready
	prefix := strings.Trim(dir, "/")
	if prefix != "" {
		prefix += "/"
	}
	folders := map[string]*browseItem{}
	for _, entry := range entries {
		rest, ok := strings.CutPrefix(entry.Path, prefix)
		if !ok {
			continue
		}
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			name := rest[:i]
			item := folders[name]
			if item == nil {
				item = &browseItem{Name: name, Path: prefix + name, Dir: true}
				folders[name] = item
			}
			item.Files++
			item.Size += entry.Size
			continue
		}
		item := browseItem{Name: rest, Path: entry.Path, Size: entry.Size, Mtime: entry.Mtime, Chosen: "none"}
		if chosen.covers(entry.Path) {
			item.Chosen = "all"
			if held {
				if info, err := os.Stat(filepath.Join(folder.Path, filepath.FromSlash(entry.Path))); err == nil && info.Size() == entry.Size {
					item.Here = true
				}
			}
		}
		view.Items = append(view.Items, item)
	}
	for _, item := range folders {
		key := item.Path + "/"
		switch {
		case chosen.covers(key):
			item.Chosen = "all"
		case chosen.under(key):
			item.Chosen = "some"
		default:
			item.Chosen = "none"
		}
		view.Items = append(view.Items, *item)
	}
	sort.Slice(view.Items, func(i, j int) bool {
		a, b := view.Items[i], view.Items[j]
		if a.Dir != b.Dir {
			return a.Dir
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	data, _ := json.Marshal(view)
	return string(data)
}

// Choose chooses (on) or leaves out (off) a file or folder (dir; path "" is
// the whole folder) of a room folder: what is chosen is kept on the phone
// and synced both ways. Left out, the phone's copy goes, unless it has a
// change the computers do not have yet (that stays on the phone). Leaving
// everything out stops keeping the folder.
func Choose(folderID, path string, dir, on bool) error {
	r, err := current()
	if err != nil {
		return err
	}
	choosing.Lock()
	defer choosing.Unlock()
	sync := r.Sync()
	if sync == nil {
		return errors.New(text("go_not_in_room"))
	}
	var name string
	for _, item := range sync.RoomFolders() {
		if item.ID == folderID {
			name = item.Name
		}
	}
	if name == "" {
		return errors.New(text("go_folder_gone"))
	}
	entries, ready := sync.Browse(folderID)
	config := r.Config()
	folder, held := heldFolder(config.Folders, folderID)
	chosen := selectionOf(folder, held)
	before := strings.Join(chosen.only(), "|") + strconv.FormatBool(chosen[""])

	key := strings.Trim(path, "/")
	if dir && key != "" {
		key += "/"
	}
	if key != "" {
		if _, err := index.CleanPath(strings.TrimSuffix(key, "/")); err != nil {
			return errors.New("not a path of the folder")
		}
	}
	if on {
		if chosen.covers(key) {
			return nil
		}
		if key == "" {
			chosen = selection{"": true}
		} else {
			for chosenPath := range chosen {
				if dir && strings.HasPrefix(chosenPath, key) {
					delete(chosen, chosenPath)
				}
			}
			chosen[key] = true
		}
	} else {
		above := ""
		switch {
		case key == "":
		case chosen[""]:
			above = "\x00" // the whole folder
		default:
			above = chosen.ancestor(key)
		}
		if above != "" && !ready {
			return errors.New(text("go_list_loading"))
		}
		for chosenPath := range chosen {
			if chosenPath == key || (key == "" || dir) && strings.HasPrefix(chosenPath, key) {
				delete(chosen, chosenPath)
			}
		}
		if above == "\x00" {
			delete(chosen, "")
			chosen.expand(entries, "", key)
		} else if above != "" {
			delete(chosen, above)
			chosen.expand(entries, above, key)
		}
	}

	if held && strings.Join(chosen.only(), "|")+strconv.FormatBool(chosen[""]) == before {
		return nil // nothing changes
	}
	if len(chosen) == 0 {
		switch {
		case !held:
			return nil
		case key == "":
			return stopKeeping(r, sync, folder, entries)
		}
		// The last file or folder left out: the folder stays, idle.
		chosen = selection{nothingChosen: true}
	}
	if !held {
		if before, ok := idleFolder(config.Folders, folderID); ok {
			folder = before
		} else {
			folder = engine.FolderConfig{ID: folderID, Name: name, Path: newFilesPath(config, name)}
		}
	}
	folder.Only = chosen.only()
	if err := r.ChangeLive(func(c *app.Config) error {
		for i := range c.Folders {
			if c.Folders[i].ID == folderID {
				c.Folders[i] = folder
				return nil
			}
		}
		c.Folders = append(c.Folders, folder)
		return nil
	}); err != nil {
		return err
	}
	dropped, err := sync.UpsertFolder(folder)
	if err != nil {
		return err
	}
	removeCopies(folder.Path, dropped, entries)
	if idle(folder) {
		removeEmptyBelow(folder.Path)
	}
	return nil
}

// removeEmptyBelow removes the empty folders inside root (not root itself).
func removeEmptyBelow(root string) {
	entries, _ := os.ReadDir(root)
	for _, entry := range entries {
		if entry.IsDir() && entry.Name() != engine.TrashDir {
			removeEmptyDirs(filepath.Join(root, entry.Name()))
		}
	}
}

// stopKeeping stops syncing a room folder: the phone's copies go (but for
// changes the computers do not have), and so does its index (a folder kept
// again later starts afresh).
func stopKeeping(r *app.Runner, sync *engine.Engine, folder engine.FolderConfig, entries []index.Entry) error {
	removeCopies(folder.Path, sync.Records(folder.ID), entries)
	if err := r.Change(func(c *app.Config) error {
		kept := c.Folders[:0]
		for _, item := range c.Folders {
			if item.ID != folder.ID {
				kept = append(kept, item)
			}
		}
		c.Folders = kept
		return nil
	}); err != nil {
		return err
	}
	mu.Lock()
	data := dir
	mu.Unlock()
	_ = os.Remove(filepath.Join(data, "state", "index-"+folder.ID+".json"))
	_ = os.RemoveAll(filepath.Join(folder.Path, engine.TrashDir))
	removeEmptyDirs(folder.Path)
	return nil
}

// adoptNew chooses what was put in the phone's kept folders outside what is
// chosen (a file added or renamed on the phone, in the app or the Files app):
// whatever is in the phone's folder is synced, so it reaches the computers.
func adoptNew(r *app.Runner) {
	choosing.Lock()
	defer choosing.Unlock()
	if time.Since(adoptedAt) < adoptEvery {
		return
	}
	adoptedAt = time.Now()
	sync := r.Sync()
	if sync == nil {
		return
	}
	for _, folder := range r.Config().Folders {
		if folder.Access != "" || len(folder.Only) == 0 {
			continue // photos, or all of it is synced
		}
		chosen := selectionOf(folder, true)
		added := newOnPhone(folder.Path, chosen)
		gone := goneFiles(folder, chosen, sync.Records(folder.ID))
		if len(added) == 0 && (len(gone) == 0 || len(gone) == len(chosen)) {
			continue // (nothing chosen would be the whole folder: the last file stays)
		}
		for _, key := range added {
			chosen[key] = true
		}
		if len(added) > 0 || len(gone) < len(chosen) {
			for _, key := range gone {
				delete(chosen, key)
			}
		}
		folder.Only = chosen.only()
		if err := r.ChangeLive(func(c *app.Config) error {
			for i := range c.Folders {
				if c.Folders[i].ID == folder.ID {
					c.Folders[i].Only = folder.Only
				}
			}
			return nil
		}); err != nil {
			continue
		}
		_, _ = sync.UpsertFolder(folder)
	}
}

// goneFiles lists the files chosen one by one that are deleted (on the
// phone and the computers: renamed, or deleted on either side), to choose no
// longer.
func goneFiles(folder engine.FolderConfig, chosen selection, records []index.Record) []string {
	deleted := map[string]bool{}
	for _, record := range records {
		if record.Deleted {
			deleted[record.Path] = true
		}
	}
	var gone []string
	for key := range chosen {
		if key == "" || strings.HasSuffix(key, "/") || !deleted[key] {
			continue
		}
		if _, err := os.Lstat(filepath.Join(folder.Path, filepath.FromSlash(key))); os.IsNotExist(err) {
			gone = append(gone, key)
		}
	}
	return gone
}

// newOnPhone lists what is in the folder root and not chosen: files, and
// folders ("dir/") with nothing chosen inside.
func newOnPhone(root string, chosen selection) []string {
	var added []string
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == root {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		key := filepath.ToSlash(rel)
		name := entry.Name()
		if strings.HasPrefix(name, ".") || index.Ignored(name) || entry.Type()&fs.ModeSymlink != 0 {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if _, err := index.CleanPath(key); err != nil {
			return nil
		}
		if entry.IsDir() {
			switch {
			case chosen.covers(key + "/"):
				return filepath.SkipDir
			case !chosen.under(key + "/"):
				added = append(added, key+"/")
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type().IsRegular() && !chosen.covers(key) {
			added = append(added, key)
		}
		return nil
	})
	return added
}

// forgetMissing stops keeping the room folders whose folder on the phone is
// gone (deleted in the Files app): the phone no longer keeps them, and the
// computers keep every file (the engine never takes a missing folder's files
// as deleted).
//
// Before that, folders the app's own: on iOS an app's folder moves when the
// app is updated, so they are looked for where the app is now. A photo
// folder that cannot be made again is set aside too (the app sets it again
// when photos are backed up): one missing folder would keep everything else
// from syncing.
func forgetMissing(r *app.Runner, data string) {
	followApp(r, data)
	var gone []string
	for _, folder := range r.Config().Folders {
		if folder.Access == engine.AccessSend {
			if os.MkdirAll(folder.Path, 0o755) != nil {
				gone = append(gone, folder.ID)
			}
			continue
		}
		if folder.Access != "" {
			continue
		}
		if info, err := os.Stat(folder.Path); err != nil || !info.IsDir() {
			gone = append(gone, folder.ID)
		}
	}
	if len(gone) == 0 {
		return
	}
	_ = r.Change(func(c *app.Config) error {
		kept := c.Folders[:0]
		for _, folder := range c.Folders {
			if !contains(gone, folder.ID) {
				kept = append(kept, folder)
			}
		}
		c.Folders = kept
		return nil
	})
	for _, id := range gone {
		_ = os.Remove(filepath.Join(data, "state", "index-"+id+".json"))
	}
}

// followApp moves the folders in an earlier folder of the app (iOS: the app
// updated) to where the app is now.
func followApp(r *app.Runner, data string) {
	moved := func(folders []engine.FolderConfig) bool {
		changed := false
		for i, folder := range folders {
			if path := withApp(folder.Path, data); path != folder.Path {
				folders[i].Path, changed = path, true
			}
		}
		return changed
	}
	config := r.Config()
	needed := moved(append([]engine.FolderConfig(nil), config.Folders...))
	for _, list := range config.RoomFolders {
		needed = needed || moved(append([]engine.FolderConfig(nil), list...))
	}
	if !needed {
		return
	}
	_ = r.Change(func(c *app.Config) error {
		moved(c.Folders)
		for _, list := range c.RoomFolders {
			moved(list)
		}
		return nil
	})
}

// The part of an iOS app's paths that changes when the app is updated.
const appContainer = "/Containers/Data/Application/"

// withApp is path in the app's folder of now, data being in it; path itself
// if it is not in one of the app's folders.
func withApp(path, data string) string {
	i, j := strings.Index(path, appContainer), strings.Index(data, appContainer)
	if i < 0 || j < 0 {
		return path
	}
	rest := path[i+len(appContainer):]
	k := strings.IndexByte(rest, '/')
	if k < 0 {
		return path
	}
	now := data[j+len(appContainer):]
	if m := strings.IndexByte(now, '/'); m >= 0 {
		now = now[:m]
	}
	return data[:j+len(appContainer)] + now + rest[k:]
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// removeCopies removes the phone's copies of files no longer kept: each one
// still as it was indexed, of which a computer has the same content.
func removeCopies(root string, records []index.Record, entries []index.Entry) {
	others := make(map[string]index.Entry, len(entries))
	for _, entry := range entries {
		others[entry.Path] = entry
	}
	for _, record := range records {
		if record.Deleted {
			continue
		}
		other, ok := others[record.Path]
		if !ok || !other.SameContent(record.Entry) {
			continue // a change the computers do not have: it stays here
		}
		full := filepath.Join(root, filepath.FromSlash(record.Path))
		info, err := os.Stat(full)
		if err != nil || info.IsDir() || info.Size() != record.Size || info.ModTime().UnixMilli() != record.LocalMtime {
			continue
		}
		if os.Remove(full) == nil {
			for parent := filepath.Dir(full); parent != root && strings.HasPrefix(parent, root); parent = filepath.Dir(parent) {
				if os.Remove(parent) != nil {
					break
				}
			}
		}
	}
}

// trashKept: how long the phone keeps what the computers deleted (in each
// folder's engine.TrashDir, hidden): a phone has little room, and the
// computers keep their own.
const trashKept = 30 * 24 * time.Hour

// pruneTrash removes the deletions in a folder's trash older than keep (the
// trash holds one folder per moment, named by engine.TrashStamp).
func pruneTrash(folder string, keep time.Duration) {
	trash := filepath.Join(folder, engine.TrashDir)
	entries, err := os.ReadDir(trash)
	if err != nil {
		return
	}
	for _, entry := range entries {
		at, err := time.ParseInLocation(engine.TrashStamp, entry.Name(), time.Local)
		if err == nil && time.Since(at) > keep {
			_ = os.RemoveAll(filepath.Join(trash, entry.Name()))
		}
	}
}

// removeEmptyDirs removes root if nothing but empty folders is left in it.
func removeEmptyDirs(root string) {
	var dirs []string
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			dirs = append(dirs, path)
		}
		return nil
	})
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Remove(dirs[i]) // only empty ones go
	}
}

// newFilesPath is a folder in the files root for a room folder named name:
// its name, numbered if another folder (of this room or another) has it or
// something is there already.
func newFilesPath(config app.Config, name string) string {
	mu.Lock()
	root := filesRoot
	if root == "" {
		root = filepath.Join(dir, "files")
	}
	mu.Unlock()
	used := map[string]bool{}
	for _, folder := range config.Folders {
		used[filepath.Clean(folder.Path)] = true
	}
	for _, list := range config.RoomFolders {
		for _, folder := range list {
			used[filepath.Clean(folder.Path)] = true
		}
	}
	base := cleanName(name)
	for n := 1; ; n++ {
		candidate := filepath.Join(root, base)
		if n > 1 {
			candidate = filepath.Join(root, base+" ("+strconv.Itoa(n)+")")
		}
		if used[candidate] {
			continue
		}
		if entries, err := os.ReadDir(candidate); err == nil && len(entries) > 0 {
			continue
		}
		return candidate
	}
}

func cleanName(name string) string {
	clean := []rune{}
	for _, r := range name {
		if r < 0x20 || strings.ContainsRune(`/\:*?"<>|`, r) {
			r = '_'
		}
		clean = append(clean, r)
	}
	result := strings.TrimSpace(strings.TrimLeft(string(clean), "."))
	if len(result) > 80 {
		result = result[:80]
	}
	if result == "" {
		result = "Shared"
	}
	return result
}

// keptFolder is a room folder this phone keeps files of, in State.
type keptFolder struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Files    int    `json:"files"`
	Pending  int    `json:"pending"`
	Incoming int    `json:"incoming"`
}

func keptFolders(config app.Config, status engine.Status) []keptFolder {
	out := []keptFolder{}
	for _, folder := range config.Folders {
		if folder.Access != "" || idle(folder) {
			continue
		}
		kept := keptFolder{ID: folder.ID, Name: folder.Name, Path: folder.Path}
		for _, item := range status.Folders {
			if item.ID == folder.ID {
				kept.Files, kept.Pending, kept.Incoming = item.Files, item.Pending, item.Incoming
			}
		}
		out = append(out, kept)
	}
	return out
}
