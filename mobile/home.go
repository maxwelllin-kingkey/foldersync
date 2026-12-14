package foldersync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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

// The phone's file browser. The app opens on one list (Home): the folders
// of the room's computers and the phone's own (the inbox). A folder lists
// (List) its files as the computers have them, with what is on the phone.
// A file is opened (Fetch) without being kept: it is fetched like a chosen
// file, copied into a cache, and no longer chosen. Pictures have thumbnails
// the computers make. Files added on the phone (Place) are chosen until the
// computers have them, then go from the phone. What was listed is kept, so
// a folder still shows (on the phone's last word) while no computer is on.

// homeFolder is a folder in Home.
type homeFolder struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind: "computer" (a folder of the computers) or "phone" (the inbox:
	// the files given to the phone, which the computers receive).
	Kind string `json:"kind"`
	// Online: a device that has the folder is connected.
	Online bool `json:"online"`
	// Kept: how much of it is kept on the phone: "all", "some" or "none".
	Kept string `json:"kept"`
	// Pending: files on their way, either way.
	Pending int `json:"pending"`
}

type homeView struct {
	Room string `json:"room"`
	// Computers: the devices connected now, by name.
	Computers []string `json:"computers"`
	// Connecting: no computer connected yet, but one may be on its way (the
	// sync is starting, joining the room, or reaching someone there).
	Connecting bool         `json:"connecting"`
	Folders    []homeFolder `json:"folders"`
	Photos     struct {
		// On: the phone's photos go to the computers by themselves.
		On      bool `json:"on"`
		Waiting int  `json:"waiting"`
	} `json:"photos"`
}

// savedFolder is a folder of the room as last seen.
type savedFolder struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Seen int64  `json:"seen"`
}

// savedForget: a folder not seen for this long leaves the list.
const savedForget = 30 * 24 * time.Hour

// Home is the app's first screen as JSON (see homeView).
func Home() string {
	view := homeView{Computers: []string{}, Folders: []homeFolder{}}
	r, err := current()
	if err != nil {
		data, _ := json.Marshal(view)
		return string(data)
	}
	state := r.State()
	config := r.Config()
	view.Room = state.Room
	for _, device := range state.Sync.Devices {
		view.Computers = append(view.Computers, device.Name)
	}
	mu.Lock()
	syncing := running
	mu.Unlock()
	view.Connecting = len(view.Computers) == 0 && (!syncing || !state.Running || !state.Sync.InRoom || state.Sync.Others > 0)
	if view.Room == "" {
		data, _ := json.Marshal(view)
		return string(data)
	}
	sweep(r)
	inbox := inboxID(config.DeviceID)
	pending := map[string]int{}
	for _, folder := range state.Sync.Folders {
		pending[folder.ID] = folder.Pending + folder.Incoming
	}
	seen := map[string]homeFolder{}
	if sync := r.Sync(); sync != nil {
		for _, item := range sync.RoomFolders() {
			if item.ID != inbox {
				seen[item.ID] = homeFolder{ID: item.ID, Name: item.Name, Kind: "computer", Online: len(item.Devices) > 0}
			}
		}
	}
	saved := rememberFolders(config.Room, seen)
	for _, folder := range saved {
		if _, ok := seen[folder.ID]; !ok {
			seen[folder.ID] = homeFolder{ID: folder.ID, Name: folder.Name, Kind: "computer"}
		}
	}
	for _, folder := range config.Folders {
		if folder.Access != "" || folder.ID == inbox {
			continue
		}
		if _, ok := seen[folder.ID]; !ok {
			seen[folder.ID] = homeFolder{ID: folder.ID, Name: folder.Name, Kind: "computer"}
		}
	}
	for id, item := range seen {
		item.Kept = "none"
		if folder, held := heldFolder(config.Folders, id); held {
			item.Kept = "some"
			if len(folder.Only) == 0 {
				item.Kept = "all"
			}
		}
		item.Pending = pending[id]
		view.Folders = append(view.Folders, item)
	}
	sort.Slice(view.Folders, func(i, j int) bool {
		a, b := strings.ToLower(view.Folders[i].Name), strings.ToLower(view.Folders[j].Name)
		if a != b {
			return a < b
		}
		return view.Folders[i].ID < view.Folders[j].ID
	})
	for _, folder := range config.Folders {
		if folder.ID == inbox {
			view.Folders = append(view.Folders, homeFolder{ID: inbox, Name: folder.Name, Kind: "phone", Online: true, Kept: "all", Pending: pending[inbox]})
		}
	}
	photos := sendFolders(config.Folders)
	view.Photos.On = len(photos) > 0
	if view.Photos.On {
		view.Photos.Waiting = backup.progress(photos).Pending
	}
	data, _ := json.Marshal(view)
	return string(data)
}

// rememberFolders keeps the room's folders seen now with those seen before
// (in this room), and returns them all.
func rememberFolders(room string, seen map[string]homeFolder) []savedFolder {
	file := stateFile("room-folders.json")
	var saved struct {
		Room    string        `json:"room"`
		Folders []savedFolder `json:"folders"`
	}
	if data, err := os.ReadFile(file); err == nil {
		_ = json.Unmarshal(data, &saved)
	}
	if saved.Room != room {
		saved.Room, saved.Folders = room, nil
	}
	now := time.Now()
	changed := false
	kept := saved.Folders[:0]
	for _, folder := range saved.Folders {
		if item, ok := seen[folder.ID]; ok {
			if folder.Name != item.Name || now.Sub(time.UnixMilli(folder.Seen)) > time.Hour {
				folder.Name, folder.Seen, changed = item.Name, now.UnixMilli(), true
			}
		} else if now.Sub(time.UnixMilli(folder.Seen)) > savedForget {
			changed = true
			continue
		}
		kept = append(kept, folder)
	}
	saved.Folders = kept
	for id, item := range seen {
		found := false
		for _, folder := range saved.Folders {
			found = found || folder.ID == id
		}
		if !found {
			saved.Folders = append(saved.Folders, savedFolder{ID: id, Name: item.Name, Seen: now.UnixMilli()})
			changed = true
		}
	}
	if changed {
		writeJSON(file, saved)
	}
	return saved.Folders
}

// listItem is a file or folder in List.
type listItem struct {
	Name string `json:"name"`
	// Path: relative, "/"-separated (a folder's without the trailing "/").
	Path  string `json:"path"`
	Dir   bool   `json:"dir,omitempty"`
	Size  int64  `json:"size"`
	Files int    `json:"files,omitempty"`
	Mtime int64  `json:"mtime,omitempty"`
	// Kept: "all" (kept on the phone), "some" (a folder of which some is) or "none".
	Kept string `json:"kept"`
	// Local: the file on the phone, to open (kept, or fetched before).
	Local string `json:"local,omitempty"`
	// Loading: the file is on its way to the phone (Done of Total bytes).
	Loading bool  `json:"loading,omitempty"`
	Done    int64 `json:"done,omitempty"`
	Total   int64 `json:"total,omitempty"`
	// Uploading: on the phone, not yet on a computer.
	Uploading bool `json:"uploading,omitempty"`
	// Thumb: a thumbnail (JPEG) a computer made of the picture.
	Thumb string `json:"thumb,omitempty"`
}

type listView struct {
	// Known: the folder's files are known (from a computer now, or as last seen).
	Known bool `json:"known"`
	// Online: a device that has the folder is connected.
	Online bool `json:"online"`
	// Kept: how much of this folder (dir) is kept on the phone.
	Kept  string     `json:"kept"`
	Items []listItem `json:"items"`
}

// savedEntry is a file of a folder as last listed.
type savedEntry struct {
	Path  string `json:"p"`
	Size  int64  `json:"s"`
	Mtime int64  `json:"m"`
	Root  string `json:"r,omitempty"`
}

// List lists (JSON, see listView) one level, dir ("" the top, or "a/b"), of
// a folder of Home. Call it again every few seconds while it is shown.
func List(folderID, dir string) string {
	view := listView{Kept: "none", Items: []listItem{}}
	r, err := current()
	if err != nil {
		data, _ := json.Marshal(view)
		return string(data)
	}
	sweep(r)
	config := r.Config()
	prefix := strings.Trim(dir, "/")
	if prefix != "" {
		prefix += "/"
	}
	if folderID == inboxID(config.DeviceID) {
		view = listInbox(r, config, folderID, prefix)
		data, _ := json.Marshal(view)
		return string(data)
	}
	folder, held := heldFolder(config.Folders, folderID)
	chosen := selectionOf(folder, held)
	switch {
	case chosen.covers(prefix):
		view.Kept = "all"
	case chosen.under(prefix):
		view.Kept = "some"
	}
	sync := r.Sync()
	entries, known, online := listing(sync, folderID)
	view.Known, view.Online = known, online
	folders := map[string]*listItem{}
	listed := map[string]bool{}
	var wantThumbs []savedEntry
	for _, entry := range entries {
		rest, ok := strings.CutPrefix(entry.Path, prefix)
		if !ok {
			continue
		}
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			name := rest[:i]
			item := folders[name]
			if item == nil {
				item = &listItem{Name: name, Path: prefix + name, Dir: true}
				folders[name] = item
			}
			item.Files++
			item.Size += entry.Size
			continue
		}
		listed[rest] = true
		item := listItem{Name: rest, Path: entry.Path, Size: entry.Size, Mtime: entry.Mtime, Kept: "none"}
		if chosen.covers(entry.Path) {
			item.Kept = "all"
			if local := filepath.Join(folder.Path, filepath.FromSlash(entry.Path)); held && sameSize(local, entry.Size) {
				item.Local = local
			}
		}
		if item.Local == "" {
			if cached := cachePath(folderID, entry.Path); cachedCopy(cached, entry) {
				item.Local = cached
			}
		}
		if item.Local == "" && sync != nil {
			if done, total, wanted := sync.Progress(folderID, entry.Path); wanted {
				item.Loading, item.Done, item.Total = true, done, total
			} else if fetching(folderID, entry.Path) || item.Kept == "all" {
				item.Loading, item.Total = true, entry.Size
			}
		}
		if item.Local == "" && entry.Root != "" && engine.Thumbnailable(entry.Path) {
			if thumb := thumbPath(entry.Root); fileExists(thumb) {
				item.Thumb = thumb
			} else if online {
				wantThumbs = append(wantThumbs, entry)
			}
		}
		view.Items = append(view.Items, item)
	}
	for _, item := range folders {
		key := item.Path + "/"
		switch {
		case chosen.covers(key):
			item.Kept = "all"
		case chosen.under(key):
			item.Kept = "some"
		default:
			item.Kept = "none"
		}
		view.Items = append(view.Items, *item)
	}
	// What the phone put in the folder that the computers do not have yet.
	if held {
		local, _ := os.ReadDir(filepath.Join(folder.Path, filepath.FromSlash(prefix)))
		for _, entry := range local {
			name := entry.Name()
			if !shownLocal(entry) || listed[name] || folders[name] != nil {
				continue
			}
			full := filepath.Join(folder.Path, filepath.FromSlash(prefix+name))
			item := listItem{Name: name, Path: prefix + name, Kept: "all", Uploading: true}
			if entry.IsDir() {
				item.Dir = true
			} else if info, err := entry.Info(); err == nil {
				item.Size, item.Mtime, item.Local = info.Size(), info.ModTime().UnixMilli(), full
			}
			view.Items = append(view.Items, item)
		}
	}
	sortItems(view.Items)
	if sync != nil {
		fetchThumbs(sync, folderID, wantThumbs)
	}
	data, _ := json.Marshal(view)
	return string(data)
}

// listInbox lists the inbox as the phone has it (its files are all here).
func listInbox(r *app.Runner, config app.Config, folderID, prefix string) listView {
	view := listView{Known: true, Online: true, Kept: "all", Items: []listItem{}}
	folder, ok := heldFolder(config.Folders, folderID)
	if !ok {
		return view
	}
	remote := map[string]savedEntry{}
	if sync := r.Sync(); sync != nil {
		entries, _, _ := listing(sync, folderID)
		for _, entry := range entries {
			remote[entry.Path] = entry
		}
	}
	local, _ := os.ReadDir(filepath.Join(folder.Path, filepath.FromSlash(prefix)))
	for _, entry := range local {
		if !shownLocal(entry) {
			continue
		}
		name := entry.Name()
		item := listItem{Name: name, Path: prefix + name, Kept: "all", Dir: entry.IsDir()}
		full := filepath.Join(folder.Path, filepath.FromSlash(prefix+name))
		if item.Dir {
			_ = filepath.WalkDir(full, func(_ string, d fs.DirEntry, err error) error {
				if err == nil && d.Type().IsRegular() {
					item.Files++
					if info, err := d.Info(); err == nil {
						item.Size += info.Size()
					}
				}
				return nil
			})
		} else if info, err := entry.Info(); err == nil {
			item.Size, item.Mtime, item.Local = info.Size(), info.ModTime().UnixMilli(), full
			there, ok := remote[item.Path]
			item.Uploading = !ok || there.Size != item.Size
		}
		view.Items = append(view.Items, item)
	}
	sortItems(view.Items)
	return view
}

// listing is what the computers hold of a folder: now, or as last listed
// (known: either is there), and whether a device that has it is connected.
func listing(sync *engine.Engine, folderID string) (entries []savedEntry, known, online bool) {
	if sync != nil {
		for _, item := range sync.RoomFolders() {
			if item.ID == folderID {
				online = len(item.Devices) > 0
			}
		}
		if online {
			live, ready := sync.Browse(folderID)
			if ready {
				entries = make([]savedEntry, 0, len(live))
				for _, entry := range live {
					entries = append(entries, savedEntry{Path: entry.Path, Size: entry.Size, Mtime: entry.Mtime, Root: entry.Root})
				}
				saveListing(folderID, entries)
				return entries, true, true
			}
		}
	}
	entries, known = loadListing(folderID)
	return entries, known, online
}

var (
	listingMu    sync.Mutex
	listingSaved = map[string]string{} // folder → what was saved last (a digest)
)

func saveListing(folderID string, entries []savedEntry) {
	data, _ := json.Marshal(entries)
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:8])
	listingMu.Lock()
	same := listingSaved[folderID] == digest
	listingSaved[folderID] = digest
	listingMu.Unlock()
	if !same {
		writeFile(stateFile("listing-"+folderID+".json"), data)
	}
}

func loadListing(folderID string) ([]savedEntry, bool) {
	data, err := os.ReadFile(stateFile("listing-" + folderID + ".json"))
	if err != nil {
		return nil, false
	}
	var entries []savedEntry
	if json.Unmarshal(data, &entries) != nil {
		return nil, false
	}
	return entries, true
}

// liveEntry is a file of a folder as the computers have it now, or last had it.
func liveEntry(sync *engine.Engine, folderID, path string) (savedEntry, bool) {
	entries, _, _ := listing(sync, folderID)
	for _, entry := range entries {
		if entry.Path == path {
			return entry, true
		}
	}
	return savedEntry{}, false
}

func sortItems(items []listItem) {
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.Dir != b.Dir {
			return a.Dir
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
}

// shownLocal: a file or folder on the phone the browser shows.
func shownLocal(entry fs.DirEntry) bool {
	name := entry.Name()
	if strings.HasPrefix(name, ".") || index.Ignored(name) || entry.Type()&fs.ModeSymlink != 0 {
		return false
	}
	return entry.IsDir() || entry.Type().IsRegular()
}

// ---- opening a file without keeping it --------------------------------------

// fetchView is Fetch's answer.
type fetchView struct {
	// Local: the file on the phone, ready to open.
	Local   string `json:"local,omitempty"`
	Loading bool   `json:"loading,omitempty"`
	Done    int64  `json:"done,omitempty"`
	Total   int64  `json:"total,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Fetch gets a file of a folder ready to open (JSON, see fetchView): the
// phone's copy if it has one, else it starts bringing it (not to keep: it
// goes into a cache). Call it again while it is loading.
func Fetch(folderID, path string) string {
	answer := func(view fetchView) string {
		data, _ := json.Marshal(view)
		return string(data)
	}
	r, err := current()
	if err != nil {
		return answer(fetchView{Error: err.Error()})
	}
	sweep(r)
	config := r.Config()
	path = strings.Trim(path, "/")
	folder, held := heldFolder(config.Folders, folderID)
	if held {
		local := filepath.Join(folder.Path, filepath.FromSlash(path))
		if folderID == inboxID(config.DeviceID) {
			if fileExists(local) {
				return answer(fetchView{Local: local})
			}
			return answer(fetchView{Error: text("go_file_gone")})
		}
		if selectionOf(folder, true).covers(path) && !fetching(folderID, path) {
			sync := r.Sync()
			entry, found := liveEntry(sync, folderID, path)
			if fileExists(local) && (!found || sameSize(local, entry.Size)) {
				return answer(fetchView{Local: local})
			}
			view := fetchView{Loading: true, Total: entry.Size}
			if sync != nil {
				if done, total, wanted := sync.Progress(folderID, path); wanted {
					view.Done, view.Total = done, total
				}
			}
			return answer(view)
		}
	}
	sync := r.Sync()
	entry, found := liveEntry(sync, folderID, path)
	if !found {
		return answer(fetchView{Error: text("go_file_gone")})
	}
	if cached := cachePath(folderID, path); cachedCopy(cached, entry) {
		_ = os.WriteFile(cached+".used", nil, 0o644) // (pruneCache: opened lately)
		return answer(fetchView{Local: cached})
	}
	_, _, online := listing(sync, folderID)
	if !online {
		return answer(fetchView{Error: text("go_computer_off")})
	}
	if !fetching(folderID, path) {
		addTemp(tempFile{Folder: folderID, Path: path, Since: time.Now().UnixMilli()})
		if err := Choose(folderID, path, false, true); err != nil {
			dropTemp(folderID, path)
			return answer(fetchView{Error: err.Error()})
		}
	}
	view := fetchView{Loading: true, Total: entry.Size}
	if done, total, wanted := sync.Progress(folderID, path); wanted {
		view.Done, view.Total = done, total
	}
	return answer(view)
}

// Keep keeps (on) a file or folder (dir) of a room folder on the phone,
// synced both ways, or stops keeping it (path "" with dir: all of it).
func Keep(folderID, path string, dir, on bool) error {
	key := strings.Trim(path, "/")
	tempMu.Lock()
	loadTemps()
	for k, temp := range temps {
		if temp.Folder == folderID && (temp.Path == key || dir && (key == "" || strings.HasPrefix(temp.Path, key+"/"))) {
			delete(temps, k)
		}
	}
	saveTemps()
	tempMu.Unlock()
	return Choose(folderID, path, dir, on)
}

// Place is where the app puts a file named name that the phone adds to a
// folder of Home (dir in it: "" the top): a free path on the phone ("name
// (2).ext" when the name is taken). A file put in a folder of the
// computers is kept until they have it, then goes from the phone.
func Place(folderID, dir, name string) (string, error) {
	r, err := current()
	if err != nil {
		return "", err
	}
	config := r.Config()
	prefix := strings.Trim(dir, "/")
	if prefix != "" {
		if _, err := index.CleanPath(prefix); err != nil {
			return "", errors.New("not a folder of the folder")
		}
		prefix += "/"
	}
	folder, held := heldFolder(config.Folders, folderID)
	if folderID == inboxID(config.DeviceID) {
		if !held {
			return "", errors.New(text("go_folder_gone"))
		}
		place := filepath.Join(folder.Path, filepath.FromSlash(prefix))
		if err := os.MkdirAll(place, 0o755); err != nil {
			return "", err
		}
		return InboxPlace(place, name), nil
	}
	taken := map[string]bool{}
	entries, _, _ := listing(r.Sync(), folderID)
	for _, entry := range entries {
		taken[strings.ToLower(entry.Path)] = true
	}
	name = cleanName(filepath.Base(name))
	extension := filepath.Ext(name)
	stem := strings.TrimSuffix(name, extension)
	if stem == "" {
		stem, extension = name, ""
	}
	var key string
	for n := 1; ; n++ {
		candidate := name
		if n > 1 {
			candidate = stem + " (" + strconv.Itoa(n) + ")" + extension
		}
		key = prefix + candidate
		local := ""
		if held {
			local = filepath.Join(folder.Path, filepath.FromSlash(key))
		}
		if !taken[strings.ToLower(key)] && (local == "" || !fileExists(local)) {
			break
		}
	}
	covered := held && selectionOf(folder, true).covers(key)
	if !covered {
		addTemp(tempFile{Folder: folderID, Path: key, Up: true, Since: time.Now().UnixMilli()})
		if err := Choose(folderID, key, false, true); err != nil {
			dropTemp(folderID, key)
			return "", err
		}
		folder, _ = heldFolder(r.Config().Folders, folderID)
	}
	full := filepath.Join(folder.Path, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return "", err
	}
	return full, nil
}

// Delete deletes a file or folder of a folder of Home that is on the phone
// (kept, or in the inbox): on the computers too.
func Delete(folderID, path string) error {
	r, err := current()
	if err != nil {
		return err
	}
	key := strings.Trim(path, "/")
	if key == "" {
		return errors.New(text("go_cannot_delete"))
	}
	if _, err := index.CleanPath(key); err != nil {
		return errors.New(text("go_cannot_delete"))
	}
	folder, held := heldFolder(r.Config().Folders, folderID)
	if !held || !selectionOf(folder, true).covers(key) && !selectionOf(folder, true).covers(key+"/") {
		return errors.New(text("go_cannot_delete"))
	}
	full := filepath.Join(folder.Path, filepath.FromSlash(key))
	if !fileExists(full) {
		return errors.New(text("go_file_gone"))
	}
	return os.RemoveAll(full)
}

// tempFile is a file chosen for a while: fetched to be opened (it goes into
// the cache), or put on the phone for the computers (Up: it goes once they
// have it).
type tempFile struct {
	Folder string `json:"folder"`
	Path   string `json:"path"`
	Up     bool   `json:"up,omitempty"`
	Since  int64  `json:"since"`
}

var (
	tempMu      sync.Mutex
	temps       map[string]tempFile
	sweptAt     time.Time
	sweepRuns   sync.Mutex
	tempsLoaded string // the data folder they were loaded from
)

// tempGiveUp: a fetch that has not finished in this long stops (the file is
// no longer chosen).
const tempGiveUp = 24 * time.Hour

const sweepEvery = 1500 * time.Millisecond

func tempKey(folderID, path string) string { return folderID + "\x00" + path }

// loadTemps reads the temporary files (tempMu held).
func loadTemps() {
	mu.Lock()
	data := dir
	mu.Unlock()
	if temps != nil && tempsLoaded == data {
		return
	}
	temps, tempsLoaded = map[string]tempFile{}, data
	var list []tempFile
	if raw, err := os.ReadFile(stateFile("temporary.json")); err == nil && json.Unmarshal(raw, &list) == nil {
		for _, temp := range list {
			temps[tempKey(temp.Folder, temp.Path)] = temp
		}
	}
}

// saveTemps writes them (tempMu held).
func saveTemps() {
	list := make([]tempFile, 0, len(temps))
	for _, temp := range temps {
		list = append(list, temp)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Folder+list[i].Path < list[j].Folder+list[j].Path })
	writeJSON(stateFile("temporary.json"), list)
}

func addTemp(temp tempFile) {
	tempMu.Lock()
	defer tempMu.Unlock()
	loadTemps()
	temps[tempKey(temp.Folder, temp.Path)] = temp
	saveTemps()
}

func dropTemp(folderID, path string) {
	tempMu.Lock()
	defer tempMu.Unlock()
	loadTemps()
	delete(temps, tempKey(folderID, path))
	saveTemps()
}

// fetching: the file is being fetched to be opened.
func fetching(folderID, path string) bool {
	tempMu.Lock()
	defer tempMu.Unlock()
	loadTemps()
	temp, ok := temps[tempKey(folderID, path)]
	return ok && !temp.Up
}

// sweep finishes the temporary files whose time is up: a fetched file is
// copied into the cache, a file put on the phone is with the computers;
// either is chosen no longer (the phone's copy goes, safely: only when a
// computer has the same content).
func sweep(r *app.Runner) {
	if !sweepRuns.TryLock() {
		return
	}
	defer sweepRuns.Unlock()
	tempMu.Lock()
	loadTemps()
	if time.Since(sweptAt) < sweepEvery || len(temps) == 0 {
		tempMu.Unlock()
		return
	}
	sweptAt = time.Now()
	list := make([]tempFile, 0, len(temps))
	for _, temp := range temps {
		list = append(list, temp)
	}
	tempMu.Unlock()
	sync := r.Sync()
	if sync == nil {
		return
	}
	for _, temp := range list {
		folder, held := heldFolder(r.Config().Folders, temp.Folder)
		exact := held && contains(folder.Only, temp.Path)
		if !exact {
			dropTemp(temp.Folder, temp.Path) // kept otherwise now (or no longer)
			continue
		}
		full := filepath.Join(folder.Path, filepath.FromSlash(temp.Path))
		var record index.Record
		for _, item := range sync.Records(temp.Folder) {
			if item.Path == temp.Path && !item.Deleted {
				record = item
			}
		}
		done := false
		if temp.Up {
			remote, found := liveEntry(sync, temp.Folder, temp.Path)
			switch {
			case !fileExists(full) && record.Path == "":
				done = true // taken away on the phone before it went
			case found && record.Path != "" && remote.Root == record.Root && remote.Size == record.Size:
				done = true
			}
		} else {
			if record.Path != "" && sameSize(full, record.Size) {
				entry := savedEntry{Path: temp.Path, Size: record.Size, Mtime: record.Mtime, Root: record.Root}
				cached := cachePath(temp.Folder, temp.Path)
				if copyInto(full, cached, time.UnixMilli(record.Mtime)) == nil && cachedCopy(cached, entry) {
					done = true
				}
			}
			if time.Since(time.UnixMilli(temp.Since)) > tempGiveUp {
				done = true
			}
		}
		if !done {
			continue
		}
		dropTemp(temp.Folder, temp.Path)
		_ = Choose(temp.Folder, temp.Path, false, false)
	}
}

// ---- the cache: files opened, thumbnails -------------------------------------

// cacheLimit / cacheKept: the cache's size, and how long a file stays in it.
const (
	cacheLimit = 2 << 30
	cacheKept  = 14 * 24 * time.Hour
)

func cacheDir(parts ...string) string {
	mu.Lock()
	data := dir
	mu.Unlock()
	return filepath.Join(append([]string{data, "cache"}, parts...)...)
}

func cachePath(folderID, path string) string {
	return cacheDir("files", folderID, filepath.FromSlash(path))
}

// cachedCopy: the cache holds entry's content (as its size and time say).
func cachedCopy(cached string, entry savedEntry) bool {
	info, err := os.Stat(cached)
	return err == nil && info.Mode().IsRegular() && info.Size() == entry.Size && info.ModTime().UnixMilli() == entry.Mtime
}

func thumbPath(root string) string {
	sum := sha256.Sum256([]byte(root))
	return cacheDir("thumbs", hex.EncodeToString(sum[:12])+".jpg")
}

// pruneCache removes the files opened long ago, and the oldest while the
// cache is larger than cacheLimit.
func pruneCache() {
	type cached struct {
		path string
		size int64
		at   time.Time
	}
	var files []cached
	var total int64
	_ = filepath.WalkDir(cacheDir(), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		at := info.ModTime()
		if used, err := os.Stat(path + ".used"); err == nil {
			at = used.ModTime()
		}
		if strings.HasSuffix(path, ".used") {
			return nil
		}
		files = append(files, cached{path, info.Size(), at})
		total += info.Size()
		return nil
	})
	sort.Slice(files, func(i, j int) bool { return files[i].at.Before(files[j].at) })
	for _, file := range files {
		if total <= cacheLimit && time.Since(file.at) < cacheKept {
			break
		}
		if os.Remove(file.path) == nil {
			_ = os.Remove(file.path + ".used")
			total -= file.size
		}
	}
	removeEmptyDirs(cacheDir("files"))
}

var (
	thumbMu     sync.Mutex
	thumbBusy   = map[string]bool{}
	thumbFailed = map[string]time.Time{}
	thumbSlots  = make(chan struct{}, 2)
)

// thumbRetry: a thumbnail no device made is not asked for again for this long.
const thumbRetry = 10 * time.Minute

// thumbsAtOnce: thumbnails one List asks for (the rest, on the next calls).
const thumbsAtOnce = 24

// fetchThumbs asks the computers for the thumbnails of pictures listed.
func fetchThumbs(sync *engine.Engine, folderID string, entries []savedEntry) {
	started := 0
	for _, entry := range entries {
		if started >= thumbsAtOnce {
			return
		}
		thumbMu.Lock()
		failed, hasFailed := thumbFailed[entry.Root]
		skip := thumbBusy[entry.Root] || hasFailed && time.Since(failed) < thumbRetry
		if !skip {
			thumbBusy[entry.Root] = true
		}
		thumbMu.Unlock()
		if skip {
			continue
		}
		started++
		go func(root string) {
			thumbSlots <- struct{}{}
			defer func() { <-thumbSlots }()
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			defer cancel()
			data, err := sync.Thumbnail(ctx, folderID, root)
			if err == nil {
				writeFile(thumbPath(root), data)
			}
			thumbMu.Lock()
			delete(thumbBusy, root)
			if err != nil {
				thumbFailed[root] = time.Now()
			}
			thumbMu.Unlock()
		}(entry.Root)
	}
}

// ---- files ----------------------------------------------------------------------

func stateFile(name string) string {
	mu.Lock()
	data := dir
	mu.Unlock()
	return filepath.Join(data, "state", name)
}

func writeJSON(path string, value any) {
	data, err := json.Marshal(value)
	if err == nil {
		writeFile(path, data)
	}
}

// writeFile writes data whole (into a temporary file renamed over path).
func writeFile(path string, data []byte) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	temporary := path + ".new"
	if os.WriteFile(temporary, data, 0o644) == nil {
		_ = os.Rename(temporary, path)
	}
}

// copyInto copies a file to target (made anew), dated at.
func copyInto(from, target string, at time.Time) error {
	data, err := os.Open(from)
	if err != nil {
		return err
	}
	defer data.Close()
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	temporary := target + ".new"
	out, err := os.Create(temporary)
	if err != nil {
		return err
	}
	if _, err := out.ReadFrom(data); err != nil {
		out.Close()
		_ = os.Remove(temporary)
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporary, target); err != nil {
		return err
	}
	return os.Chtimes(target, at, at)
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func sameSize(path string, size int64) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() == size
}
