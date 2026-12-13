package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"streaming-cdn-sync/internal/index"
	"streaming-cdn-sync/internal/pcp"
)

const (
	// relayFileLimit: larger files go only over direct connections (PCP/1 §8.1).
	relayFileLimit = 200 << 20
	parallelFiles  = 3
	piecesInFlight = 4
	pieceTimeout   = 30 * time.Second
)

// job is one file this device wants: entry.Path is where it goes.
type job struct {
	folder *folderState
	entry  index.Entry
	busy   bool
	next   time.Time
}

type pieceResult struct {
	data []byte
	err  error
}

type pieceWait struct {
	peerID string
	size   int
	buf    []byte
	done   chan pieceResult
}

type transfers struct {
	engine *Engine
	wake   chan struct{}

	mu        sync.Mutex
	jobs      map[string]*job
	active    map[string]bool
	nextID    uint32
	waits     map[uint32]*pieceWait
	manifests map[string]chan []string
	hashCache map[string][]string
	sendLocks map[string]*sync.Mutex
	// partials: pieces already checked in partial files, by path.
	partials map[string]*partialState
	// served counts pieces sent to other members.
	served atomic.Int64
	// servedBytes counts the bytes of those pieces.
	servedBytes atomic.Int64
	// fetchedBytes counts the bytes of the pieces other members sent here.
	fetchedBytes atomic.Int64
	// links: storage links members sent, by file id; linkWaits: downloads waiting for one.
	links     map[string]*cloudSource
	linkWaits map[string]chan *cloudSource
	// putAsked / putFailedAt: pages asked to put a file into storage, and those that could not.
	putAsked    map[string]time.Time
	putFailedAt map[string]time.Time
	// storageWait: since when a download has waited for its file to reach storage, by file id.
	storageWait map[string]time.Time
	// progress: bytes here and in all of the downloads running, by partial file.
	progress map[string][2]int64
	// thumbs: thumbnails being made for other members (a few at a time).
	thumbs chan struct{}
}

func newTransfers(engine *Engine) *transfers {
	return &transfers{
		engine: engine, wake: make(chan struct{}, 1),
		jobs: map[string]*job{}, active: map[string]bool{}, waits: map[uint32]*pieceWait{},
		manifests: map[string]chan []string{}, hashCache: map[string][]string{}, sendLocks: map[string]*sync.Mutex{},
		partials: map[string]*partialState{},
		links:    map[string]*cloudSource{}, linkWaits: map[string]chan *cloudSource{},
		putAsked: map[string]time.Time{}, putFailedAt: map[string]time.Time{}, storageWait: map[string]time.Time{},
		thumbs: make(chan struct{}, 2),
	}
}

func jobKey(folder *folderState, path string) string { return folder.config.ID + "\x00" + path }

// want queues entry's content for entry.Path (replacing an older want for the same path).
func (t *transfers) want(folder *folderState, entry index.Entry) { t.queue(folder, entry, false) }

// wantBusy is want for a path already marked busy (its file moved aside for a conflict copy).
func (t *transfers) wantBusy(folder *folderState, entry index.Entry) { t.queue(folder, entry, true) }

func (t *transfers) queue(folder *folderState, entry index.Entry, busy bool) {
	if !entry.Deleted {
		// Show it at once, as on its way; the download replaces the placeholder.
		t.engine.config.Shell.Coming(folder.config, t.engine.fullPath(folder, entry.Path), entry.Size, time.UnixMilli(entry.Mtime))
	}
	t.mu.Lock()
	key := jobKey(folder, entry.Path)
	if existing := t.jobs[key]; existing != nil {
		if busy && existing.busy {
			folder.index.SetBusy(entry.Path, false) // one mark is enough
		}
		existing.entry = entry
		existing.busy = existing.busy || busy
		existing.next = time.Time{}
	} else {
		t.jobs[key] = &job{folder: folder, entry: entry, busy: busy}
	}
	t.mu.Unlock()
	t.kick()
}

// kick: something changed (a new want, a new peer index); try waiting jobs now.
func (t *transfers) kick() {
	t.mu.Lock()
	for _, waiting := range t.jobs {
		waiting.next = time.Time{}
	}
	t.mu.Unlock()
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

// Pending lists the files this device is waiting for, by folder.
func (t *transfers) pending() map[string][]string {
	t.mu.Lock()
	defer t.mu.Unlock()
	result := map[string][]string{}
	for _, waiting := range t.jobs {
		result[waiting.folder.config.ID] = append(result[waiting.folder.config.ID], waiting.entry.Path)
	}
	return result
}

func (t *transfers) run(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		t.startJobs(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.wake:
		case <-ticker.C:
		}
	}
}

func (t *transfers) startJobs(ctx context.Context) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	for key, waiting := range t.jobs {
		if len(t.active) >= parallelFiles {
			return
		}
		if t.active[key] || now.Before(waiting.next) {
			continue
		}
		t.active[key] = true
		go t.execute(ctx, key, waiting.folder, waiting.entry)
	}
}

func (t *transfers) execute(ctx context.Context, key string, folder *folderState, entry index.Entry) {
	err := t.fetch(ctx, folder, entry)
	stale := false
	t.mu.Lock()
	delete(t.active, key)
	current := t.jobs[key]
	switch {
	case current == nil:
	case err == nil && current.entry.Root == entry.Root && index.Compare(current.entry.Version, entry.Version) == index.Equal:
		delete(t.jobs, key)
		if current.busy {
			folder.index.SetBusy(entry.Path, false)
		}
	case err != nil && (current.entry.Root != entry.Root || current.entry.Deleted != entry.Deleted):
		// Something else is wanted at this path now: the partial download is of no use.
		// (A deletion that failed is not "something else": it waits like any retry.)
		stale = true
		current.next = time.Time{}
	case err != nil:
		wait := 10 * time.Second
		if entry.Deleted {
			wait = 2 * time.Second // a file in use: usually free again in a moment
		}
		current.next = time.Now().Add(wait)
	}
	t.mu.Unlock()
	if stale || current == nil && err != nil {
		t.dropPartial(folder, entry)
	}
	t.engine.logger.Debug("fetch done", "path", entry.Path, "err", err)
	if err != nil && !errors.Is(err, errNoSource) && !errors.Is(err, errWaitingUpload) {
		t.engine.logger.Info("fetch failed, will retry", "folder", folder.config.Name, "path", entry.Path, "err", err)
	}
	t.kick()
}

var errNoSource = errors.New("no device has this content right now")

// storageWaitLimit: how long a device with storage waits for a file to reach it before taking the relay.
const storageWaitLimit = 10 * time.Minute

// errWaitingUpload: a page is putting the file into storage; the download continues once it is there.
var errWaitingUpload = errors.New("waiting for a page to put the file into storage")

// fetch gets entry's content into place: copied from a file here with the
// same content (a rename or a duplicate), or downloaded from a device that
// has it; written beside the target, checked, and only then moved in.
func (t *transfers) fetch(ctx context.Context, folder *folderState, entry index.Entry) error {
	if entry.Deleted {
		return t.engine.deleteLocal(folder, entry)
	}
	target := t.engine.fullPath(folder, entry.Path)
	partial := target + index.PartialSuffix
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	got := false
	if source := t.localCopy(entry.Root); source != "" {
		if copyFile(source, partial) == nil {
			if content, err := index.HashFile(partial); err == nil && content.Root == entry.Root {
				got = true
			}
		}
		if !got {
			_ = os.Remove(partial)
		}
	}
	t.engine.logger.Debug("fetch", "path", entry.Path, "localCopy", got)
	if !got {
		// The partial file is kept when an attempt fails: the next one, from
		// any source, starts from the pieces it has.
		var err error
		if got, err = t.download(ctx, folder, entry, partial); !got {
			if err == nil {
				err = errNoSource
			}
			return err
		}
	}
	err := t.install(folder, entry, partial, target)
	if err != nil {
		_ = os.Remove(partial)
		t.remember(partial, "", nil)
	}
	return err
}

// download gets the content from the cheapest place that has it: a page's
// upload waiting in storage; members connected directly (all at once);
// storage (this device's own, or through a link another member signs);
// and only then members reached through the relay, within its allowance.
func (t *transfers) download(ctx context.Context, folder *folderState, entry index.Entry, partial string) (bool, error) {
	fileID := pcp.FileID(entry.Root)
	sources := t.sources(entry.Root)
	var direct, relayed []*peerState
	for _, peer := range sources {
		if peer.peer.Relayed() {
			relayed = append(relayed, peer)
		} else {
			direct = append(direct, peer)
		}
	}
	t.engine.cloud.mu.Lock()
	incoming := t.engine.cloud.incoming[fileID]
	t.engine.cloud.mu.Unlock()
	t.engine.logger.Debug("fetch sources", "path", entry.Path, "direct", len(direct), "relayed", len(relayed), "incoming", incoming)
	var lastErr error
	if incoming {
		if ok, err := t.fromOwnStorage(ctx, folder, entry, partial); ok {
			return true, nil
		} else if err != nil {
			lastErr = err
		}
	}
	if len(direct) > 0 {
		if err := t.swarmDownload(ctx, direct, entry, partial); err == nil {
			return true, nil
		} else {
			lastErr = err
		}
	}
	if !incoming {
		if ok, err := t.fromOwnStorage(ctx, folder, entry, partial); ok {
			return true, nil
		} else if err != nil {
			lastErr = err
		}
	}
	if len(relayed) > 0 {
		// A web page reached through the relay puts the file into storage
		// for this device to take from there (unless it could not).
		var pages []*peerState
		for _, peer := range relayed {
			t.engine.mu.Lock()
			web := peer.web
			t.engine.mu.Unlock()
			if web {
				pages = append(pages, peer)
			}
		}
		if t.engine.config.Cloud != nil && len(pages) > 0 && !t.putFailed(fileID) {
			t.askPut(pages, fileID, entry.Size)
			if len(pages) == len(relayed) {
				return false, errWaitingUpload
			}
		}
		if ok, err := t.fromLinkedStorage(ctx, relayed, entry, partial); ok {
			return true, nil
		} else if err != nil {
			return false, err // storage is there: the relay is not used for content
		}
		// With storage of its own, this device waits a while for the file to
		// reach it (the other computer uploads it) rather than take the relay.
		if t.engine.config.Cloud != nil {
			t.mu.Lock()
			since, waiting := t.storageWait[fileID]
			if !waiting {
				since = time.Now()
				t.storageWait[fileID] = since
			}
			t.mu.Unlock()
			if time.Since(since) < storageWaitLimit {
				return false, errWaitingUpload
			}
		}
		// No member can sign a link to storage: the relay, within its allowance.
		if err := t.swarmDownload(ctx, relayed, entry, partial); err == nil {
			return true, nil
		} else {
			lastErr = err
		}
	}
	return false, lastErr
}

// dropPartial removes a partial download no longer wanted.
func (t *transfers) dropPartial(folder *folderState, entry index.Entry) {
	partial := t.engine.fullPath(folder, entry.Path) + index.PartialSuffix
	_ = os.Remove(partial)
	t.remember(partial, "", nil)
}

// install moves a checked file into place, unless the file there changed
// since it was indexed (the scanner then indexes the edit, and the two
// versions meet as a conflict at the next exchange).
func (t *transfers) install(folder *folderState, entry index.Entry, partial, target string) error {
	record := folder.index.Get(entry.Path)
	if info, err := os.Stat(target); err == nil && !index.PlaceholderOnly(info) {
		if record == nil || record.Deleted || info.Size() != record.Size || info.ModTime().UnixMilli() != record.LocalMtime {
			return errors.New("the file here changed meanwhile")
		}
	}
	// Made a placeholder before it is moved in: converting it at its final path
	// briefly kept a program opening it from reading it.
	t.engine.config.Shell.Synced(folder.config, partial, false)
	if err := os.Rename(partial, target); err != nil {
		return err
	}
	mtime := time.UnixMilli(entry.Mtime)
	_ = os.Chtimes(target, mtime, mtime)
	info, err := os.Stat(target)
	if err != nil {
		return err
	}
	folder.index.Put(entry, info.ModTime().UnixMilli())
	// It came from a device that has it: the same here and there.
	t.engine.config.Shell.Synced(folder.config, target, true)
	t.engine.changedFolder(folder.config.ID)
	return nil
}

// sources: connected members whose index has this content, or who say they hold some of it.
func (t *transfers) sources(root string) []*peerState {
	var list []*peerState
	fileID := pcp.FileID(root)
	for _, peer := range t.engine.syncPeers() {
		t.engine.mu.Lock()
		has := peer.roots[root] || peer.have[fileID] != nil
		t.engine.mu.Unlock()
		if has {
			list = append(list, peer)
		}
	}
	// Direct connections first: they are faster and cost nothing.
	for i := 0; i < len(list); i++ {
		for j := i + 1; j < len(list); j++ {
			if list[i].peer.Relayed() && !list[j].peer.Relayed() {
				list[i], list[j] = list[j], list[i]
			}
		}
	}
	return list
}

// localCopy: a file in any synced folder here that still holds this content.
func (t *transfers) localCopy(root string) string {
	for _, folder := range t.engine.folderList() {
		for _, record := range folder.index.All() {
			if record.Deleted || record.Root != root {
				continue
			}
			copied := record
			if t.engine.unchangedOnDisk(folder, &copied) {
				return t.engine.fullPath(folder, record.Path)
			}
		}
	}
	return ""
}

func (t *transfers) requestManifest(ctx context.Context, peer *peerState, fileID string) ([]string, error) {
	key := peer.peer.ID + "\x00" + fileID
	answer := make(chan []string, 1)
	t.mu.Lock()
	t.manifests[key] = answer
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		delete(t.manifests, key)
		t.mu.Unlock()
	}()
	if err := peer.peer.SendControl(manifestRequest{T: "manifest-request", FileID: fileID}); err != nil {
		return nil, err
	}
	select {
	case hashes := <-answer:
		return hashes, nil
	case <-time.After(20 * time.Second):
		return nil, errors.New("no piece list in time")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (t *transfers) requestPiece(ctx context.Context, peer *peerState, fileID string, pieceIndex int) ([]byte, error) {
	t.mu.Lock()
	t.nextID++
	requestID := t.nextID
	waiting := &pieceWait{peerID: peer.peer.ID, size: -1, done: make(chan pieceResult, 1)}
	t.waits[requestID] = waiting
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		delete(t.waits, requestID)
		t.mu.Unlock()
	}()
	if err := peer.peer.SendControl(pieceRequest{T: "piece-request", FileID: fileID, Index: pieceIndex, RequestID: requestID}); err != nil {
		return nil, err
	}
	select {
	case result := <-waiting.done:
		if result.err == nil {
			t.fetchedBytes.Add(int64(len(result.data)))
		}
		return result.data, result.err
	case <-time.After(pieceTimeout):
		_ = peer.peer.SendControl(map[string]any{"t": "piece-cancel", "requestId": requestID})
		return nil, errors.New("piece timed out")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (t *transfers) peerGone(peerID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, waiting := range t.waits {
		if waiting.peerID == peerID {
			select {
			case waiting.done <- pieceResult{err: errors.New("the device left")}:
			default:
			}
		}
	}
	delete(t.sendLocks, peerID)
}

// ---- packets from peers ------------------------------------------------------

func (t *transfers) onControl(peer *peerState, kind string, data []byte) {
	switch kind {
	case "manifest-request":
		var packet manifestRequest
		if json.Unmarshal(data, &packet) != nil {
			return
		}
		if hashes := t.hashesFor(packet.FileID); hashes != nil {
			_ = peer.peer.SendControl(manifest{T: "manifest", FileID: packet.FileID, Hashes: hashes})
		}
	case "manifest":
		var packet manifest
		if json.Unmarshal(data, &packet) != nil || len(packet.Hashes) > pcp.MaxPieces {
			return
		}
		t.mu.Lock()
		answer := t.manifests[peer.peer.ID+"\x00"+packet.FileID]
		t.mu.Unlock()
		if answer != nil {
			select {
			case answer <- packet.Hashes:
			default:
			}
		}
	case "have":
		t.onHave(peer, data)
	case "have-request":
		t.onHaveRequest(peer, data)
	case "piece-request":
		var packet pieceRequest
		if json.Unmarshal(data, &packet) != nil {
			return
		}
		go t.serve(peer, packet)
	case "thumb-request":
		var packet thumbRequest
		if json.Unmarshal(data, &packet) != nil {
			return
		}
		go t.serveThumb(peer, packet)
	case "piece-reject":
		var packet pieceReject
		if json.Unmarshal(data, &packet) != nil {
			return
		}
		t.deliver(peer.peer.ID, packet.RequestID, pieceResult{err: fmt.Errorf("refused: %.40s", packet.Reason)})
	}
}

func (t *transfers) onBulk(peerID string, text bool, data []byte) {
	if text {
		var marker pieceMarker
		if json.Unmarshal(data, &marker) != nil {
			return
		}
		t.mu.Lock()
		waiting := t.waits[marker.RequestID]
		t.mu.Unlock()
		if waiting == nil || waiting.peerID != peerID {
			return
		}
		switch marker.T {
		case "piece":
			if marker.Size >= 0 && marker.Size <= 1<<30 {
				t.mu.Lock()
				waiting.size = marker.Size
				waiting.buf = make([]byte, 0, marker.Size)
				t.mu.Unlock()
			}
		case "piece-end":
			t.mu.Lock()
			result := pieceResult{data: waiting.buf}
			if waiting.size < 0 || len(waiting.buf) != waiting.size {
				result = pieceResult{err: errors.New("piece arrived incomplete")}
			}
			t.mu.Unlock()
			t.deliver(peerID, marker.RequestID, result)
		}
		return
	}
	requestID, chunk, err := pcp.UnframeChunk(data)
	if err != nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	waiting := t.waits[requestID]
	if waiting == nil || waiting.peerID != peerID || waiting.size < 0 || len(waiting.buf)+len(chunk) > waiting.size {
		return
	}
	waiting.buf = append(waiting.buf, chunk...)
}

func (t *transfers) deliver(peerID string, requestID uint32, result pieceResult) {
	t.mu.Lock()
	waiting := t.waits[requestID]
	t.mu.Unlock()
	if waiting == nil || waiting.peerID != peerID {
		return
	}
	select {
	case waiting.done <- result:
	default:
	}
}

// ---- serving -------------------------------------------------------------------

// localFile finds a file here holding the content with this id, still unchanged on disk.
func (t *transfers) localFile(fileID string) (string, index.Record, bool) {
	for _, folder := range t.engine.folderList() {
		for _, record := range folder.index.All() {
			if record.Deleted || pcp.FileID(record.Root) != fileID {
				continue
			}
			copied := record
			if t.engine.unchangedOnDisk(folder, &copied) {
				return t.engine.fullPath(folder, record.Path), record, true
			}
		}
	}
	return "", index.Record{}, false
}

func (t *transfers) hashesFor(fileID string) []string {
	t.mu.Lock()
	cached := t.hashCache[fileID]
	t.mu.Unlock()
	if cached != nil {
		return cached
	}
	full, record, ok := t.localFile(fileID)
	if !ok {
		return nil
	}
	content, err := index.HashFile(full)
	if err != nil || content.Root != record.Root {
		return nil
	}
	t.mu.Lock()
	if len(t.hashCache) > 256 {
		t.hashCache = map[string][]string{}
	}
	t.hashCache[fileID] = content.Hashes
	t.mu.Unlock()
	return content.Hashes
}

func (t *transfers) serve(peer *peerState, request pieceRequest) {
	reject := func(reason string) {
		_ = peer.peer.SendControl(pieceReject{T: "piece-reject", RequestID: request.RequestID, Reason: reason})
	}
	full, record, ok := t.localFile(request.FileID)
	if !ok || request.Index < 0 || request.Index >= pcp.PieceCount(record.Size, record.PieceSize) {
		reject("unavailable")
		return
	}
	if peer.peer.Relayed() && record.Size > relayFileLimit {
		reject("relay_limit")
		return
	}
	if peer.peer.Relayed() && t.engine.cloudHas(request.FileID) {
		reject("use_cloud") // the member downloads it from storage instead, with a link it asks for
		return
	}
	if peer.peer.Relayed() && t.engine.config.Relay.Left() <= 0 {
		reject("relay_quota")
		return
	}
	offset := int64(request.Index) * record.PieceSize
	length := record.PieceSize
	if offset+length > record.Size {
		length = record.Size - offset
	}
	file, err := os.Open(full)
	if err != nil {
		reject("unavailable")
		return
	}
	defer file.Close()
	data := make([]byte, length)
	if _, err := io.ReadFull(io.NewSectionReader(file, offset, length), data); err != nil {
		reject("unavailable")
		return
	}
	if !t.sendData(peer, request.RequestID, data) {
		return
	}
	t.served.Add(1)
	t.servedBytes.Add(int64(len(data)))
	if peer.peer.Relayed() {
		t.engine.config.Relay.Add(len(data))
	}
}

// sendData sends the answer to a request (a piece, a thumbnail): a marker
// with its size, its chunks, an end marker. One at a time per peer: the
// markers and chunks of an answer stay together.
func (t *transfers) sendData(peer *peerState, requestID uint32, data []byte) bool {
	t.mu.Lock()
	lock := t.sendLocks[peer.peer.ID]
	if lock == nil {
		lock = &sync.Mutex{}
		t.sendLocks[peer.peer.ID] = lock
	}
	t.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), pieceTimeout)
	defer cancel()
	start, _ := json.Marshal(pieceMarker{T: "piece", RequestID: requestID, Size: len(data)})
	if peer.peer.SendBulkText(ctx, string(start)) != nil {
		return false
	}
	for sent := 0; sent < len(data); sent += pcp.ChunkData {
		end := sent + pcp.ChunkData
		if end > len(data) {
			end = len(data)
		}
		if peer.peer.SendBulk(ctx, pcp.FrameChunk(requestID, data[sent:end])) != nil {
			return false
		}
	}
	finish, _ := json.Marshal(pieceMarker{T: "piece-end", RequestID: requestID})
	return peer.peer.SendBulkText(ctx, string(finish)) == nil
}

func copyFile(from, to string) error {
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := os.Create(to)
	if err != nil {
		return err
	}
	if _, err := io.Copy(target, source); err != nil {
		target.Close()
		return err
	}
	return target.Close()
}

// wanted: a download for this path is queued or running.
func (t *transfers) wanted(folder *folderState, path string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.jobs[jobKey(folder, path)] != nil
}
