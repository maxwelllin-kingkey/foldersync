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
	"time"

	"streaming-cdn-sync/internal/index"
	"streaming-cdn-sync/internal/pcp"
)

// The user's own storage (docs/FOLDER_SYNC.md §6): every file is uploaded
// as it is, under "<folder name>/<path>", beside a small piece list under
// ".foldersync/pieces/<file id>.json". Members that cannot reach this
// device directly (a relay would carry the bytes) download from there with
// links this device signs, and a web page uploads into
// ".foldersync/incoming/<file id>" with a signed upload link. So the relay,
// which the service pays for, carries only small control messages.

const (
	// linkLifetime: how long a signed link lasts (members pass them on).
	linkLifetime = 3 * 24 * time.Hour
	// maxLinkUpload: a single upload by link is limited to 5 GiB.
	maxLinkUpload = 5 << 30
)

type cloudState struct {
	mu sync.Mutex
	// uploaded: per folder, path → root now stored.
	uploaded map[string]map[string]string
	// checked: file id → when its object was last seen to hold it (for signing links).
	checked map[string]time.Time
	// incoming: file ids a page uploaded into storage for this device to take in.
	incoming map[string]bool
	pending  int
	err      string
	wake     chan struct{}
}

func newCloudState() *cloudState {
	return &cloudState{uploaded: map[string]map[string]string{}, checked: map[string]time.Time{}, incoming: map[string]bool{}, wake: make(chan struct{}, 1)}
}

// storeName is the folder's name in storage: a share link's folder uses its synced folder's.
func storeName(config FolderConfig) string {
	if config.Store != "" {
		return sanitizeName(config.Store)
	}
	return sanitizeName(config.Name)
}

func (e *Engine) objectKey(folder *folderState, path string) string {
	return e.config.Cloud.Key(storeName(folder.config) + "/" + path)
}

func (e *Engine) manifestKey(fileID string) string {
	return e.config.Cloud.Key(".foldersync/pieces/" + fileID + ".json")
}

func (e *Engine) incomingKey(fileID string) string {
	return e.config.Cloud.Key(".foldersync/incoming/" + fileID)
}

func (e *Engine) cloudFile(folderID string) string {
	return filepath.Join(e.config.StateDir, "cloud-"+folderID+".json")
}

func (e *Engine) loadCloud(folder *folderState) {
	state := map[string]string{}
	if data, err := os.ReadFile(e.cloudFile(folder.config.ID)); err == nil {
		_ = json.Unmarshal(data, &state)
	}
	e.cloud.mu.Lock()
	e.cloud.uploaded[folder.config.ID] = state
	e.cloud.mu.Unlock()
}

func (e *Engine) saveCloud(folderID string) {
	e.cloud.mu.Lock()
	data, _ := json.Marshal(e.cloud.uploaded[folderID])
	e.cloud.mu.Unlock()
	file := e.cloudFile(folderID)
	if os.WriteFile(file+".tmp", data, 0o600) == nil {
		_ = os.Rename(file+".tmp", file)
	}
}

func (e *Engine) kickCloud() {
	if e.config.Cloud == nil || !e.config.CloudUpload {
		return
	}
	select {
	case e.cloud.wake <- struct{}{}:
	default:
	}
}

// CloudStatus is what the app shows about storage.
type CloudStatus struct {
	Enabled  bool   `json:"enabled"`
	Stored   int    `json:"stored"`
	Pending  int    `json:"pending"`
	Error    string `json:"error,omitempty"`
	Incoming int    `json:"incoming"`
}

func (e *Engine) cloudStatus() CloudStatus {
	if e.config.Cloud == nil {
		return CloudStatus{}
	}
	e.cloud.mu.Lock()
	defer e.cloud.mu.Unlock()
	status := CloudStatus{Enabled: true, Pending: e.cloud.pending, Error: e.cloud.err, Incoming: len(e.cloud.incoming)}
	for _, paths := range e.cloud.uploaded {
		status.Stored += len(paths)
	}
	return status
}

// cloudLoop keeps storage the same as the folders: new and changed files
// uploaded, deleted ones removed. It runs after changes and every few minutes.
func (e *Engine) cloudLoop(ctx context.Context) {
	if e.config.Cloud == nil || !e.config.CloudUpload {
		return
	}
	for _, folder := range e.folderList() {
		e.loadCloud(folder)
	}
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		e.cloudPass(ctx)
		select {
		case <-ctx.Done():
			return
		case <-e.cloud.wake:
			// Changes come in bursts: let a burst finish.
			time.Sleep(2 * time.Second)
		case <-ticker.C:
		}
	}
}

func (e *Engine) cloudPass(ctx context.Context) {
	type work struct {
		folder *folderState
		record index.Record
		drop   bool
	}
	var queue []work
	for _, folder := range e.folderList() {
		e.cloud.mu.Lock()
		uploaded := e.cloud.uploaded[folder.config.ID]
		if uploaded == nil {
			uploaded = map[string]string{}
			e.cloud.uploaded[folder.config.ID] = uploaded
		}
		e.cloud.mu.Unlock()
		for _, record := range folder.index.All() {
			e.cloud.mu.Lock()
			have, stored := uploaded[record.Path]
			e.cloud.mu.Unlock()
			switch {
			case record.Deleted && stored:
				queue = append(queue, work{folder: folder, record: record, drop: true})
			case !record.Deleted && have != record.Root:
				queue = append(queue, work{folder: folder, record: record})
			}
		}
	}
	e.cloud.mu.Lock()
	e.cloud.pending = len(queue)
	e.cloud.mu.Unlock()
	var lastErr error
	for at, item := range queue {
		if ctx.Err() != nil {
			return
		}
		var err error
		if item.drop {
			err = e.config.Cloud.Delete(ctx, e.objectKey(item.folder, item.record.Path))
		} else {
			err = e.uploadRecord(ctx, item.folder, item.record)
		}
		e.cloud.mu.Lock()
		e.cloud.pending = len(queue) - at - 1
		if err == nil {
			if item.drop {
				delete(e.cloud.uploaded[item.folder.config.ID], item.record.Path)
			} else {
				e.cloud.uploaded[item.folder.config.ID][item.record.Path] = item.record.Root
			}
		}
		e.cloud.mu.Unlock()
		if err == nil {
			e.saveCloud(item.folder.config.ID)
		} else if !errors.Is(err, errChanged) {
			lastErr = err
			e.logger.Warn("storage upload failed", "path", item.record.Path, "err", err)
		}
	}
	e.cloud.mu.Lock()
	if lastErr != nil {
		e.cloud.err = lastErr.Error()
	} else {
		e.cloud.err = ""
	}
	e.cloud.mu.Unlock()
}

var errChanged = errors.New("the file changed meanwhile")

// uploadRecord stores one file and its piece list, unless storage already
// holds that content (another computer of the room put it there).
func (e *Engine) uploadRecord(ctx context.Context, folder *folderState, record index.Record) error {
	if !e.unchangedOnDisk(folder, &record) {
		return errChanged // the scanner indexes the new version; it goes up then
	}
	key := e.objectKey(folder, record.Path)
	if _, meta, err := e.config.Cloud.Head(ctx, key); err == nil && meta["root"] == record.Root {
		return nil
	}
	fileID := pcp.FileID(record.Root)
	if hashes := e.transfers.hashesFor(fileID); hashes != nil {
		data, _ := json.Marshal(map[string]any{"root": record.Root, "pieceSize": record.PieceSize, "size": record.Size, "hashes": hashes})
		if err := e.config.Cloud.PutBytes(ctx, e.manifestKey(fileID), data, "application/json", nil); err != nil {
			return err
		}
	}
	err := e.config.Cloud.PutFile(ctx, key, e.fullPath(folder, record.Path), map[string]string{"root": record.Root, "piece-size": fmt.Sprint(record.PieceSize)})
	if err == nil {
		e.cloud.mu.Lock()
		e.cloud.checked[fileID] = time.Now()
		e.cloud.mu.Unlock()
	}
	return err
}

// ---- links for other members ----------------------------------------------

type cloudSource struct {
	T        string `json:"t"`
	FileID   string `json:"fileId"`
	URL      string `json:"url"`
	Manifest string `json:"manifest"`
	Expires  int64  `json:"expires"`
}

// storedObject: where this content is kept in storage, if it is there now.
func (e *Engine) storedObject(ctx context.Context, fileID string) (string, bool) {
	for _, folder := range e.folderList() {
		for _, record := range folder.index.All() {
			if record.Deleted || pcp.FileID(record.Root) != fileID {
				continue
			}
			key := e.objectKey(folder, record.Path)
			e.cloud.mu.Lock()
			recent := time.Since(e.cloud.checked[fileID]) < 10*time.Minute
			e.cloud.mu.Unlock()
			if recent {
				return key, true
			}
			if _, meta, err := e.config.Cloud.Head(ctx, key); err == nil && meta["root"] == record.Root {
				e.cloud.mu.Lock()
				e.cloud.checked[fileID] = time.Now()
				e.cloud.mu.Unlock()
				return key, true
			}
		}
	}
	return "", false
}

// cloudHas: storage holds this content (checked lately), so a member can download it from there.
func (e *Engine) cloudHas(fileID string) bool {
	if e.config.Cloud == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, ok := e.storedObject(ctx, fileID)
	return ok
}

// onCloudRequest answers a member asking where in storage a file can be downloaded.
func (e *Engine) onCloudRequest(state *peerState, data []byte) {
	var packet struct {
		FileID string `json:"fileId"`
	}
	if e.config.Cloud == nil || json.Unmarshal(data, &packet) != nil || len(packet.FileID) > 64 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		key, ok := e.storedObject(ctx, packet.FileID)
		if !ok {
			return
		}
		_ = state.peer.SendControl(cloudSource{
			T: "cloud-source", FileID: packet.FileID,
			URL:      e.config.Cloud.Presign("GET", key, linkLifetime),
			Manifest: e.config.Cloud.Presign("GET", e.manifestKey(packet.FileID), linkLifetime),
			Expires:  time.Now().Add(linkLifetime).UnixMilli(),
		})
	}()
}

// onCloudPutRequest gives a page a link to upload a file into storage, for this device to take in.
func (e *Engine) onCloudPutRequest(state *peerState, data []byte) {
	var packet struct {
		FileID string `json:"fileId"`
		Size   int64  `json:"size"`
	}
	if e.config.Cloud == nil || json.Unmarshal(data, &packet) != nil || len(packet.FileID) > 64 || packet.FileID == "" || packet.Size < 0 || packet.Size > maxLinkUpload {
		return
	}
	_ = state.peer.SendControl(map[string]any{
		"t": "cloud-put", "fileId": packet.FileID,
		"url": e.config.Cloud.Presign("PUT", e.incomingKey(packet.FileID), time.Hour),
	})
}

// askPut gives pages holding a file an upload link into storage (again after ten minutes at most).
func (t *transfers) askPut(pages []*peerState, fileID string, size int64) {
	if size > maxLinkUpload {
		return
	}
	t.mu.Lock()
	if time.Since(t.putAsked[fileID]) < 10*time.Minute {
		t.mu.Unlock()
		return
	}
	t.putAsked[fileID] = time.Now()
	t.mu.Unlock()
	link := t.engine.config.Cloud.Presign("PUT", t.engine.incomingKey(fileID), time.Hour)
	for _, page := range pages {
		_ = page.peer.SendControl(map[string]any{"t": "cloud-put", "fileId": fileID, "url": link})
	}
}

// putFailed: a page could not put this file into storage lately (the relay is used instead).
func (t *transfers) putFailed(fileID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return time.Since(t.putFailedAt[fileID]) < time.Hour
}

func (e *Engine) onCloudPutFailed(data []byte) {
	var packet struct {
		FileID string `json:"fileId"`
	}
	if json.Unmarshal(data, &packet) != nil || len(packet.FileID) > 64 {
		return
	}
	e.transfers.mu.Lock()
	e.transfers.putFailedAt[packet.FileID] = time.Now()
	e.transfers.mu.Unlock()
	e.transfers.kick()
}

// onCloudPutDone: a page finished uploading into storage; the download waiting for it can go.
func (e *Engine) onCloudPutDone(data []byte) {
	var packet struct {
		FileID string `json:"fileId"`
	}
	if e.config.Cloud == nil || json.Unmarshal(data, &packet) != nil || len(packet.FileID) > 64 {
		return
	}
	e.cloud.mu.Lock()
	e.cloud.incoming[packet.FileID] = true
	e.cloud.mu.Unlock()
	e.transfers.kick()
}

// ---- downloading from storage --------------------------------------------------

// pieceReader reads a byte range of the content.
type pieceReader func(ctx context.Context, offset, length int64) (io.ReadCloser, error)

// rangeDownload fetches the missing pieces of entry from storage, each checked against its hash.
func (t *transfers) rangeDownload(ctx context.Context, read pieceReader, hashes []string, entry index.Entry, partial string) error {
	file, held, err := t.openPartial(partial, entry, hashes)
	if err != nil {
		return err
	}
	defer file.Close()
	buffer := make([]byte, entry.PieceSize)
	for piece := range hashes {
		if held[piece] {
			continue
		}
		if ctx.Err() != nil {
			t.remember(partial, entry.Root, held)
			return ctx.Err()
		}
		offset := int64(piece) * entry.PieceSize
		length := entry.PieceSize
		if offset+length > entry.Size {
			length = entry.Size - offset
		}
		body, err := read(ctx, offset, length)
		if err == nil {
			_, err = io.ReadFull(body, buffer[:length])
			body.Close()
		}
		if err == nil && pcp.PieceHash(buffer[:length]) != hashes[piece] {
			err = fmt.Errorf("piece %d from storage does not match its hash", piece)
		}
		if err == nil {
			_, err = file.WriteAt(buffer[:length], offset)
		}
		if err != nil {
			t.remember(partial, entry.Root, held)
			return err
		}
		held[piece] = true
	}
	t.remember(partial, "", nil)
	return file.Sync()
}

// manifestFrom reads a piece list from storage and checks it against the root.
func manifestFrom(body io.ReadCloser, entry index.Entry) ([]string, error) {
	defer body.Close()
	var manifest struct {
		Hashes []string `json:"hashes"`
	}
	if err := json.NewDecoder(io.LimitReader(body, 1<<20)).Decode(&manifest); err != nil {
		return nil, err
	}
	if root, err := pcp.Root(manifest.Hashes); err != nil || root != entry.Root || len(manifest.Hashes) != pcp.PieceCount(entry.Size, entry.PieceSize) {
		return nil, errors.New("the piece list in storage does not match the file")
	}
	return manifest.Hashes, nil
}

// fromOwnStorage downloads entry's content from this device's own storage:
// a page's upload waiting in "incoming", or the file's own object.
func (t *transfers) fromOwnStorage(ctx context.Context, folder *folderState, entry index.Entry, partial string) (bool, error) {
	cloud := t.engine.config.Cloud
	if cloud == nil {
		return false, nil
	}
	fileID := pcp.FileID(entry.Root)
	t.engine.cloud.mu.Lock()
	incoming := t.engine.cloud.incoming[fileID]
	t.engine.cloud.mu.Unlock()
	key := ""
	if incoming {
		key = t.engine.incomingKey(fileID)
	} else if _, meta, err := cloud.Head(ctx, t.engine.objectKey(folder, entry.Path)); err == nil && meta["root"] == entry.Root {
		key = t.engine.objectKey(folder, entry.Path)
	} else {
		return false, nil
	}
	hashes := t.hashesFromAnywhere(ctx, fileID, entry)
	if hashes == nil {
		// A page's upload has no piece list in storage: hash it whole once it is here.
		body, err := cloud.Get(ctx, key, 0, -1)
		if err != nil {
			return false, err
		}
		target, err := os.Create(partial)
		if err != nil {
			body.Close()
			return false, err
		}
		hide(partial)
		_, err = io.Copy(target, body)
		body.Close()
		target.Close()
		if err != nil {
			return false, err
		}
		if content, err := index.HashFile(partial); err != nil || content.Root != entry.Root {
			_ = os.Remove(partial)
			return false, errors.New("the upload in storage is not the announced file")
		}
	} else if err := t.rangeDownload(ctx, func(ctx context.Context, offset, length int64) (io.ReadCloser, error) {
		return cloud.Get(ctx, key, offset, length)
	}, hashes, entry, partial); err != nil {
		return false, err
	}
	if incoming {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			_ = cloud.Delete(ctx, key)
		}()
		t.engine.cloud.mu.Lock()
		delete(t.engine.cloud.incoming, fileID)
		t.engine.cloud.mu.Unlock()
	}
	return true, nil
}

// hashesFromAnywhere: the piece list from storage or from a member that has it.
func (t *transfers) hashesFromAnywhere(ctx context.Context, fileID string, entry index.Entry) []string {
	if cloud := t.engine.config.Cloud; cloud != nil {
		if body, err := cloud.Get(ctx, t.engine.manifestKey(fileID), 0, -1); err == nil {
			if hashes, err := manifestFrom(body, entry); err == nil {
				return hashes
			}
		}
	}
	for _, peer := range t.sources(entry.Root) {
		if hashes, err := t.requestManifest(ctx, peer, fileID); err == nil {
			if root, err := pcp.Root(hashes); err == nil && root == entry.Root {
				return hashes
			}
		}
	}
	return nil
}

// fromLinkedStorage downloads through a link another member signed for its storage.
func (t *transfers) fromLinkedStorage(ctx context.Context, peers []*peerState, entry index.Entry, partial string) (bool, error) {
	fileID := pcp.FileID(entry.Root)
	link := t.cloudLink(ctx, peers, fileID)
	if link == nil {
		return false, nil
	}
	get := func(ctx context.Context, url string, offset, length int64) (io.ReadCloser, error) {
		return httpRange(ctx, url, offset, length)
	}
	body, err := get(ctx, link.Manifest, 0, -1)
	if err != nil {
		return false, err
	}
	hashes, err := manifestFrom(body, entry)
	if err != nil {
		return false, err
	}
	err = t.rangeDownload(ctx, func(ctx context.Context, offset, length int64) (io.ReadCloser, error) {
		return get(ctx, link.URL, offset, length)
	}, hashes, entry, partial)
	return err == nil, err
}

// cloudLink asks the members holding a file for a storage link, and waits briefly for one.
func (t *transfers) cloudLink(ctx context.Context, peers []*peerState, fileID string) *cloudSource {
	t.mu.Lock()
	if known := t.links[fileID]; known != nil && time.Until(time.UnixMilli(known.Expires)) > time.Hour {
		t.mu.Unlock()
		return known
	}
	answer := make(chan *cloudSource, 1)
	t.linkWaits[fileID] = answer
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		delete(t.linkWaits, fileID)
		t.mu.Unlock()
	}()
	for _, peer := range peers {
		_ = peer.peer.SendControl(map[string]any{"t": "cloud-request", "fileId": fileID})
	}
	select {
	case link := <-answer:
		return link
	case <-time.After(8 * time.Second):
		return nil
	case <-ctx.Done():
		return nil
	}
}

// onCloudSource keeps a link a member sent.
func (t *transfers) onCloudSource(data []byte) {
	var link cloudSource
	if json.Unmarshal(data, &link) != nil || link.FileID == "" || !validLink(link.URL) || !validLink(link.Manifest) {
		return
	}
	t.mu.Lock()
	t.links[link.FileID] = &link
	waiting := t.linkWaits[link.FileID]
	t.mu.Unlock()
	if waiting != nil {
		select {
		case waiting <- &link:
		default:
		}
	}
}
