// Package engine syncs folders with the other devices in a room
// (docs/FOLDER_SYNC.md): it watches the folders, keeps their indexes,
// exchanges them over sync/1, decides what each change means here, and
// fetches and serves content with PCP/1 pieces.
package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"streaming-cdn-sync/internal/bucket"
	"streaming-cdn-sync/internal/index"
	"streaming-cdn-sync/internal/pcp"
	"streaming-cdn-sync/internal/room"
)

// FolderConfig is one synced folder on this device.
type FolderConfig struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
	// Only limits the folder to these files (relative, "/"-separated): a
	// share link of a few files. Empty: the whole folder.
	Only []string `json:"only,omitempty"`
	// Access is what the other members may do: "" sync both ways, AccessRead
	// only download, AccessEdit also send new versions of the files;
	// AccessSend: this device only sends (a phone's photos): what is added or
	// changed here goes out, a file removed here stays on the others, and
	// nothing from the others is taken in.
	Access string `json:"access,omitempty"`
	// Store names the folder in storage when Name is not its own (a share link's folder).
	Store string `json:"store,omitempty"`
}

// The access of a share link's folder (FolderConfig.Access).
const (
	AccessRead = "read"
	AccessEdit = "edit"
	AccessSend = "send"
)

// takes: a change from another member may be made here.
func (f *folderState) takes(entry index.Entry) bool {
	switch f.config.Access {
	case "":
		// All of it, or only the files and folders chosen of it (a phone).
		return f.index.Allowed(entry.Path)
	case AccessEdit:
		// New versions of the shared files only: nothing deleted, nothing added.
		return !entry.Deleted && f.index.Allowed(entry.Path)
	default:
		return false
	}
}

// Config sets up an engine.
type Config struct {
	DeviceID   string
	DeviceName string
	// StateDir keeps the indexes (the trash is in each folder, TrashDir).
	StateDir string
	Folders  []FolderConfig
	// AcceptRoot: folders other devices share are synced under it. Empty:
	// only the folders configured here.
	AcceptRoot string
	// Settle: how long a change must hold still before it is taken in.
	Settle time.Duration
	// FullScanEvery: a full scan for whatever the watcher missed.
	FullScanEvery time.Duration
	// OnFoldersChanged is called when a folder from another device is
	// accepted, to keep the list across restarts.
	OnFoldersChanged func([]FolderConfig)
	// Shell shows sync state in File Explorer (nil: nothing shown).
	Shell Shell
	// Relay counts what goes through the relay (nil: not limited).
	Relay *RelayMeter
	// Cloud is the user's own storage (nil: none). CloudUpload: this engine
	// keeps it up to date (the room's engine); otherwise it only signs links
	// to what is there (a share link's).
	Cloud       *bucket.Client
	CloudUpload bool
	// CloudOffer is this device's storage settings as passed to the room's
	// other computers (nil: not passed on); OnCloudOffer gets theirs.
	CloudOffer   []byte
	OnCloudOffer func([]byte)
	Logger       *slog.Logger
}

type folderState struct {
	config   FolderConfig
	index    *index.Folder
	mu       sync.Mutex
	incoming map[string][]index.Incoming // remote device → files on their way
	recheck  map[string]bool
	timer    *time.Timer
	lastSent []index.Incoming
}

type peerState struct {
	peer    *room.Peer
	device  string
	name    string
	folders map[string]bool
	// roots: content this peer holds, from its index (entries are indexed only once held).
	roots map[string]bool
	// have: what it said it holds ("have" packets: a web page's downloads and uploads), by file id.
	have map[string]*holding
	// web: a web page, not a computer running the app.
	web bool
	// offers: the folders it syncs (id → name), whether this device has them or not.
	offers map[string]string
}

// Engine is one device's sync.
type Engine struct {
	config    Config
	logger    *slog.Logger
	room      *room.Room
	transfers *transfers

	mu      sync.Mutex
	folders map[string]*folderState
	peers   map[string]*peerState
	ctx     context.Context
	changed chan string
	saves   chan string
	cloud   *cloudState
	// listings: what the others hold of the folders someone looks through (Browse).
	listings map[string]*listing

	// loops are the engine's own goroutines (saving, sending, transfers,
	// storage, each folder's watcher); Run waits for them after its context
	// ends, so the last save is complete when Run returns.
	loops sync.WaitGroup
}

// stopWithin bounds how long Run waits for its goroutines after its context ends.
const stopWithin = 5 * time.Second

// New prepares an engine; Attach gives it its room, Run starts it.
func New(config Config) (*Engine, error) {
	if config.Settle == 0 {
		config.Settle = 500 * time.Millisecond
	}
	if config.FullScanEvery == 0 {
		config.FullScanEvery = 10 * time.Minute
	}
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	if config.Shell == nil {
		config.Shell = noShell{}
	}
	engine := &Engine{
		config: config, logger: config.Logger,
		folders: map[string]*folderState{}, peers: map[string]*peerState{},
		changed: make(chan string, 64), saves: make(chan string, 64), cloud: newCloudState(),
	}
	engine.transfers = newTransfers(engine)
	for _, folder := range config.Folders {
		if _, err := engine.addFolder(folder); err != nil {
			return nil, err
		}
	}
	return engine, nil
}

// Attach sets the room this engine talks through (its Handler is the engine).
func (e *Engine) Attach(r *room.Room) { e.room = r }

// Caps is what a sync member announces.
func Caps() []string { return []string{"files", pcp.CapSync} }

func (e *Engine) addFolder(config FolderConfig) (*folderState, error) {
	if err := os.MkdirAll(config.Path, 0o755); err != nil {
		return nil, err
	}
	idx, err := index.Open(filepath.Join(e.config.StateDir, "index-"+config.ID+".json"), config.ID, config.Name)
	if err != nil {
		return nil, err
	}
	if len(config.Only) > 0 {
		idx.Limit(config.Only)
	}
	idx.SendOnly(config.Access == AccessSend)
	state := &folderState{config: config, index: idx, incoming: map[string][]index.Incoming{}, recheck: map[string]bool{}}
	e.mu.Lock()
	e.folders[config.ID] = state
	e.mu.Unlock()
	return state, nil
}

func (e *Engine) folder(id string) *folderState {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.folders[id]
}

func (e *Engine) folderList() []*folderState {
	e.mu.Lock()
	defer e.mu.Unlock()
	list := make([]*folderState, 0, len(e.folders))
	for _, state := range e.folders {
		list = append(list, state)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].config.Name < list[j].config.Name })
	return list
}

func (e *Engine) syncPeers() []*peerState {
	e.mu.Lock()
	defer e.mu.Unlock()
	list := make([]*peerState, 0, len(e.peers))
	for _, peer := range e.peers {
		list = append(list, peer)
	}
	return list
}

// Run watches and syncs until ctx ends.
func (e *Engine) Run(ctx context.Context) error {
	e.mu.Lock()
	e.ctx = ctx
	e.mu.Unlock()
	for _, state := range e.folderList() {
		e.startFolder(ctx, state)
	}
	e.loops.Go(func() { e.broadcastLoop(ctx) })
	e.loops.Go(func() { e.saveLoop(ctx) })
	e.loops.Go(func() { e.transfers.run(ctx) })
	e.loops.Go(func() { e.cloudLoop(ctx) })
	var err error
	if e.room == nil {
		<-ctx.Done()
		err = ctx.Err()
	} else {
		err = e.room.Run(ctx)
	}
	if ctx.Err() != nil {
		stopped := make(chan struct{})
		go func() { e.loops.Wait(); close(stopped) }()
		select {
		case <-stopped:
		case <-time.After(stopWithin):
			e.logger.Warn("the sync did not finish stopping in time")
		}
	}
	return err
}

// ---- the room's events ---------------------------------------------------

func (e *Engine) OnPeerReady(peer *room.Peer) {
	if !peer.HasCap(pcp.CapSync) {
		return // a web member: chat and files are the web Drop's business
	}
	e.mu.Lock()
	e.peers[peer.ID] = &peerState{peer: peer, folders: map[string]bool{}, roots: map[string]bool{}, have: map[string]*holding{}, offers: map[string]string{}}
	e.mu.Unlock()
	e.sendFolders(peer)
}

func (e *Engine) OnPeerGone(peer *room.Peer) {
	e.mu.Lock()
	delete(e.peers, peer.ID)
	e.mu.Unlock()
	e.transfers.peerGone(peer.ID)
}

func (e *Engine) OnControl(peer *room.Peer, kind string, data []byte) {
	e.mu.Lock()
	state := e.peers[peer.ID]
	e.mu.Unlock()
	if state == nil {
		return
	}
	switch kind {
	case "sync-folders":
		var packet syncFolders
		if json.Unmarshal(data, &packet) == nil && packet.Device != "" && len(packet.Device) <= 64 && len(packet.Folders) <= 64 {
			e.onFolders(state, packet)
		}
	case "sync-index-request":
		var packet syncIndexRequest
		if json.Unmarshal(data, &packet) == nil {
			e.sendIndex(state, packet.FolderID, packet.Since)
		}
	case "sync-index":
		var packet syncIndex
		if json.Unmarshal(data, &packet) == nil {
			e.onIndex(state, packet)
		}
	case "sync-changed":
		var packet syncChanged
		if json.Unmarshal(data, &packet) == nil {
			if folder := e.folder(packet.FolderID); folder != nil && state.device != "" && packet.Seq > folder.index.SeenFrom(state.device) {
				e.requestIndex(state, folder)
			}
		}
	case "cloud-config":
		e.mu.Lock()
		web := state.web || state.device == ""
		e.mu.Unlock()
		if !web && e.config.OnCloudOffer != nil && len(data) < 8<<10 {
			e.config.OnCloudOffer(append([]byte(nil), data...))
		}
	case "cloud-request":
		e.onCloudRequest(state, data)
	case "cloud-put-request":
		e.onCloudPutRequest(state, data)
	case "cloud-put-done":
		e.onCloudPutDone(data)
	case "cloud-put-failed":
		e.onCloudPutFailed(data)
	case "cloud-source":
		e.transfers.onCloudSource(data)
	case "sync-incoming":
		var packet syncIncoming
		if json.Unmarshal(data, &packet) == nil && len(packet.Files) <= 1000 {
			if folder := e.folder(packet.FolderID); folder != nil && state.device != "" {
				e.onIncoming(folder, state.device, packet.Files)
			}
		}
	default:
		e.transfers.onControl(state, kind, data)
	}
}

func (e *Engine) OnBulk(peer *room.Peer, text bool, data []byte) {
	e.transfers.onBulk(peer.ID, text, data)
}

// ---- folders and indexes ---------------------------------------------------

func (e *Engine) sendFolders(peer *room.Peer) {
	packet := syncFolders{T: "sync-folders", Device: e.config.DeviceID, DeviceName: e.config.DeviceName}
	for _, state := range e.folderList() {
		packet.Folders = append(packet.Folders, folderInfo{FolderID: state.config.ID, Name: state.config.Name, Access: state.config.Access})
	}
	_ = peer.SendControl(packet)
}

func (e *Engine) onFolders(state *peerState, packet syncFolders) {
	e.mu.Lock()
	first := state.device == ""
	state.device, state.name, state.web = packet.Device, packet.DeviceName, packet.Web
	state.offers = map[string]string{}
	if !packet.Web {
		for _, info := range packet.Folders {
			if info.FolderID != "" && len(info.FolderID) <= 64 && info.Access == "" {
				state.offers[info.FolderID] = info.Name
			}
		}
	}
	e.mu.Unlock()
	// Another computer of the room (never a web page) gets the storage settings.
	if first && !packet.Web && e.config.CloudOffer != nil {
		_ = state.peer.SendControl(json.RawMessage(e.config.CloudOffer))
	}
	for _, info := range packet.Folders {
		if info.FolderID == "" || len(info.FolderID) > 64 {
			continue
		}
		folder := e.folder(info.FolderID)
		if folder == nil {
			folder = e.accept(info)
			if folder == nil {
				continue
			}
		}
		e.mu.Lock()
		state.folders[info.FolderID] = true
		e.mu.Unlock()
		e.requestIndex(state, folder)
	}
}

// accept starts syncing a folder another device shares, under AcceptRoot.
func (e *Engine) accept(info folderInfo) *folderState {
	if e.config.AcceptRoot == "" {
		return nil
	}
	name := sanitizeName(info.Name)
	target := filepath.Join(e.config.AcceptRoot, name)
	for n := 2; ; n++ {
		if _, err := os.Stat(target); os.IsNotExist(err) || e.folderAt(target) == nil && isEmptyDir(target) {
			break
		}
		target = filepath.Join(e.config.AcceptRoot, fmt.Sprintf("%s (%d)", name, n))
	}
	config := FolderConfig{ID: info.FolderID, Name: info.Name, Path: target}
	state, err := e.addFolder(config)
	if err != nil {
		e.logger.Warn("accepting a folder failed", "folder", info.Name, "err", err)
		return nil
	}
	e.logger.Info("syncing a folder another device shares", "folder", info.Name, "path", target)
	e.mu.Lock()
	ctx := e.ctx
	e.mu.Unlock()
	if ctx != nil {
		e.startFolder(ctx, state)
	}
	if e.config.OnFoldersChanged != nil {
		list := []FolderConfig{}
		for _, folder := range e.folderList() {
			list = append(list, folder.config)
		}
		e.config.OnFoldersChanged(list)
	}
	// Tell everyone: this device now has the folder too.
	for _, peer := range e.syncPeers() {
		e.sendFolders(peer.peer)
	}
	return state
}

func (e *Engine) folderAt(path string) *folderState {
	for _, folder := range e.folderList() {
		if filepath.Clean(folder.config.Path) == filepath.Clean(path) {
			return folder
		}
	}
	return nil
}

func (e *Engine) requestIndex(state *peerState, folder *folderState) {
	since := uint64(0)
	if state.device != "" {
		since = folder.index.SeenFrom(state.device)
	}
	_ = state.peer.SendControl(syncIndexRequest{T: "sync-index-request", FolderID: folder.config.ID, Since: since})
}

// Recheck asks the other devices for their whole index of a folder again
// (now, and at the next connection): a send-only folder learns afresh which
// files the others have exactly as they are here (Shell.Synced).
func (e *Engine) Recheck(folderID string) {
	folder := e.folder(folderID)
	if folder == nil {
		return
	}
	folder.index.ForgetSeen()
	for _, peer := range e.syncPeers() {
		e.mu.Lock()
		shares := peer.device != "" && peer.folders[folderID]
		e.mu.Unlock()
		if shares {
			e.requestIndex(peer, folder)
		}
	}
}

// sendIndex sends the entries changed after since, in batches under the
// control-message limit; the last batch carries this index's sequence number.
func (e *Engine) sendIndex(state *peerState, folderID string, since uint64) {
	folder := e.folder(folderID)
	if folder == nil {
		return
	}
	entries, seq := folder.index.Since(since)
	batch := []index.Entry{}
	size := 0
	flush := func(more bool) {
		_ = state.peer.SendControl(syncIndex{T: "sync-index", FolderID: folderID, Entries: batch, Seq: seq, More: more})
		batch, size = []index.Entry{}, 0
	}
	for _, entry := range entries {
		encoded, _ := json.Marshal(entry)
		if size+len(encoded) > indexBatchBytes && len(batch) > 0 {
			flush(true)
		}
		batch = append(batch, entry)
		size += len(encoded) + 1
	}
	flush(false)
}

func (e *Engine) onIndex(state *peerState, packet syncIndex) {
	e.mu.Lock()
	device := state.device
	e.mu.Unlock()
	e.noteListing(device, packet)
	folder := e.folder(packet.FolderID)
	if folder == nil || state.device == "" || e.rootMissing(folder) {
		// A folder that is gone takes nothing in (nothing marked seen: all
		// of it comes again once the folder is back).
		return
	}
	for _, entry := range packet.Entries {
		if entry.Valid() != nil {
			continue
		}
		if !entry.Deleted {
			e.mu.Lock()
			state.roots[entry.Root] = true
			e.mu.Unlock()
			// Another device has exactly what is here: shown as synced.
			if local := folder.index.Get(entry.Path); local != nil && !local.Deleted && local.SameContent(entry) &&
				index.Compare(local.Version, entry.Version) == index.Equal && e.unchangedOnDisk(folder, local) {
				e.config.Shell.Synced(folder.config, e.fullPath(folder, entry.Path), true)
			}
		}
		e.applyRemote(folder, entry)
	}
	if !packet.More {
		folder.index.MarkSeen(state.device, packet.Seq)
		e.queueSave(folder.config.ID)
	}
	e.transfers.kick()
}

// changedFolder tells the other devices this folder's index moved on.
func (e *Engine) changedFolder(folderID string) {
	e.queueSave(folderID)
	e.kickCloud()
	select {
	case e.changed <- folderID:
	default:
	}
}

func (e *Engine) broadcastLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case folderID := <-e.changed:
			// Gather a burst of changes into one notice.
			pending := map[string]bool{folderID: true}
			timer := time.NewTimer(100 * time.Millisecond)
		gather:
			for {
				select {
				case next := <-e.changed:
					pending[next] = true
				case <-timer.C:
					break gather
				case <-ctx.Done():
					timer.Stop()
					return
				}
			}
			for id := range pending {
				folder := e.folder(id)
				if folder == nil {
					continue
				}
				_, seq := folder.index.Since(^uint64(0))
				for _, peer := range e.syncPeers() {
					_ = peer.peer.SendControl(syncChanged{T: "sync-changed", FolderID: id, Seq: seq})
				}
			}
		}
	}
}

func (e *Engine) queueSave(folderID string) {
	select {
	case e.saves <- folderID:
	default:
	}
}

func (e *Engine) saveLoop(ctx context.Context) {
	pending := map[string]bool{}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	flush := func() {
		for id := range pending {
			if folder := e.folder(id); folder != nil {
				if err := folder.index.Save(); err != nil {
					e.logger.Warn("saving an index failed", "folder", folder.config.Name, "err", err)
				}
			}
		}
		pending = map[string]bool{}
	}
	for {
		select {
		case <-ctx.Done():
			flush()
			return
		case id := <-e.saves:
			pending[id] = true
		case <-ticker.C:
			flush()
		}
	}
}

func sanitizeName(name string) string {
	clean := []rune{}
	for _, r := range name {
		if r < 0x20 || r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' {
			r = '_'
		}
		clean = append(clean, r)
	}
	result := string(clean)
	if len(result) > 80 {
		result = result[:80]
	}
	if result == "" || result == "." || result == ".." {
		result = "Shared"
	}
	return result
}

func isEmptyDir(path string) bool {
	entries, err := os.ReadDir(path)
	return err == nil && len(entries) == 0
}

// onIncoming: another device is still writing these files. Each one not
// here yet is shown at once as a placeholder (on its way); one dropped from
// the list without arriving is taken away again.
func (e *Engine) onIncoming(folder *folderState, device string, files []index.Incoming) {
	folder.mu.Lock()
	before := folder.incoming[device]
	folder.incoming[device] = files
	folder.mu.Unlock()
	now := map[string]bool{}
	for _, file := range files {
		if _, err := index.CleanPath(file.Path); err != nil || file.Size < 0 || !folder.takes(index.Entry{Path: file.Path}) {
			continue
		}
		now[file.Path] = true
		if folder.index.Get(file.Path) == nil {
			e.config.Shell.Coming(folder.config, e.fullPath(folder, file.Path), file.Size, time.Now())
		}
	}
	for _, file := range before {
		if !now[file.Path] && folder.index.Get(file.Path) == nil && !e.transfers.wanted(folder, file.Path) {
			e.config.Shell.Gone(folder.config, e.fullPath(folder, file.Path))
		}
	}
}
