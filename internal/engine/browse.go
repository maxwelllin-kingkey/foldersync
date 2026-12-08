package engine

import (
	"sort"
	"time"

	"streaming-cdn-sync/internal/index"
)

// A phone keeps none of the computers' folders whole: it learns which
// folders the room's other devices sync (RoomFolders), looks through one
// (Browse: the other devices' indexes, nothing downloaded), and syncs the
// files and folders it chose of it both ways (UpsertFolder with Only).

// RoomFolder is a folder the room's devices sync.
type RoomFolder struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Devices: the connected devices that have it, by name.
	Devices []string `json:"devices"`
	// Held: this device syncs it (all of it, or the files it chose).
	Held bool `json:"held"`
}

// listing is what the other devices hold of a folder, from their indexes.
type listing struct {
	entries  map[string]index.Entry
	seen     map[string]uint64 // device → the index sequence taken in
	complete map[string]bool   // device → its whole index has come once
	asked    time.Time
}

// browseAskEvery: how often Browse asks the devices again (it is called while
// someone looks through a folder).
const browseAskEvery = 3 * time.Second

// RoomFolders lists the folders the connected devices sync, and this
// device's own (but not the folders it only sends: a phone's photos).
func (e *Engine) RoomFolders() []RoomFolder {
	byID := map[string]*RoomFolder{}
	for _, folder := range e.folderList() {
		if folder.config.Access == "" {
			byID[folder.config.ID] = &RoomFolder{ID: folder.config.ID, Name: folder.config.Name, Devices: []string{}, Held: true}
		}
	}
	for _, peer := range e.syncPeers() {
		e.mu.Lock()
		name := peer.name
		offers := make(map[string]string, len(peer.offers))
		for id, folderName := range peer.offers {
			offers[id] = folderName
		}
		e.mu.Unlock()
		for id, folderName := range offers {
			if own := e.folder(id); own != nil && own.config.Access != "" {
				continue
			}
			item := byID[id]
			if item == nil {
				item = &RoomFolder{ID: id, Name: folderName, Devices: []string{}}
				byID[id] = item
			}
			item.Devices = append(item.Devices, name)
		}
	}
	list := make([]RoomFolder, 0, len(byID))
	for _, item := range byID {
		sort.Strings(item.Devices)
		list = append(list, *item)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Name != list[j].Name {
			return list[i].Name < list[j].Name
		}
		return list[i].ID < list[j].ID
	})
	return list
}

// Browse is what the other devices hold of a folder (their files, deletions
// left out), and whether a whole index has come from at least one of them.
// Each call asks the devices again (at most every few seconds), for what
// changed since.
func (e *Engine) Browse(folderID string) (entries []index.Entry, ready bool) {
	e.mu.Lock()
	if e.listings == nil {
		e.listings = map[string]*listing{}
	}
	list := e.listings[folderID]
	if list == nil {
		list = &listing{entries: map[string]index.Entry{}, seen: map[string]uint64{}, complete: map[string]bool{}}
		e.listings[folderID] = list
	}
	type ask struct {
		peer  *peerState
		since uint64
	}
	var asks []ask
	if time.Since(list.asked) >= browseAskEvery {
		list.asked = time.Now()
		for _, peer := range e.peers {
			if _, ok := peer.offers[folderID]; ok && peer.device != "" {
				asks = append(asks, ask{peer, list.seen[peer.device]})
			}
		}
	}
	for _, entry := range list.entries {
		if !entry.Deleted {
			entries = append(entries, entry)
		}
	}
	ready = len(list.complete) > 0
	e.mu.Unlock()
	for _, a := range asks {
		_ = a.peer.peer.SendControl(syncIndexRequest{T: "sync-index-request", FolderID: folderID, Since: a.since})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, ready
}

// noteListing takes a device's index entries into the folder's listing, if
// someone is looking through it.
func (e *Engine) noteListing(device string, packet syncIndex) {
	e.mu.Lock()
	defer e.mu.Unlock()
	list := e.listings[packet.FolderID]
	if list == nil || device == "" {
		return
	}
	for _, entry := range packet.Entries {
		if entry.Valid() != nil {
			continue
		}
		if known, ok := list.entries[entry.Path]; ok && index.Compare(known.Version, entry.Version) == index.Newer {
			continue
		}
		list.entries[entry.Path] = entry
	}
	if !packet.More {
		if packet.Seq > list.seen[device] {
			list.seen[device] = packet.Seq
		}
		list.complete[device] = true
	}
}

// UpsertFolder starts syncing a folder of the room (of which, with Only,
// just the chosen files and folders), or changes what is chosen of one it
// syncs, without stopping the engine. The caller keeps the configuration.
// Files no longer chosen are dropped from the index, not deleted on the
// other devices, and returned: the caller removes this device's copies.
func (e *Engine) UpsertFolder(config FolderConfig) (dropped []index.Record, err error) {
	if len(config.Only) == 0 {
		config.Only = nil
	}
	folder := e.folder(config.ID)
	if folder != nil {
		folder.mu.Lock()
		folder.config.Only = config.Only
		folder.mu.Unlock()
		dropped = folder.index.Limit(config.Only)
		// Files chosen now may be ones already seen in the others' indexes: all again.
		folder.index.ForgetSeen()
		e.queueSave(config.ID)
		e.scheduleFull(folder)
	} else {
		if folder, err = e.addFolder(config); err != nil {
			return nil, err
		}
		e.mu.Lock()
		ctx := e.ctx
		e.mu.Unlock()
		if ctx != nil {
			e.startFolder(ctx, folder)
		}
		e.logger.Info("syncing files of a room folder", "folder", config.Name, "chosen", len(config.Only))
	}
	for _, peer := range e.syncPeers() {
		e.sendFolders(peer.peer)
		e.mu.Lock()
		_, offers := peer.offers[config.ID]
		ready := offers && peer.device != ""
		if ready {
			peer.folders[config.ID] = true
		}
		e.mu.Unlock()
		if ready {
			e.requestIndex(peer, folder)
		}
	}
	return dropped, nil
}

// Records lists what this device's index of a folder holds (nil: no such folder).
func (e *Engine) Records(folderID string) []index.Record {
	folder := e.folder(folderID)
	if folder == nil {
		return nil
	}
	return folder.index.All()
}
