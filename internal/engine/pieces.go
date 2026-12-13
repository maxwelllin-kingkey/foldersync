package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"streaming-cdn-sync/internal/index"
	"streaming-cdn-sync/internal/pcp"
)

// Downloads take pieces from every member that has them at once, and pick
// up where they stopped (PCP/1 §8). A member "has" a file when its index
// lists it (a computer holds every file it indexes) or when it says so in a
// "have" packet: a web page announces what it holds, often only some
// pieces of a file still on its way to it.

// holding is what one member said it has of one file.
type holding struct {
	all  bool
	bits map[int]bool
}

func (h *holding) has(piece int) bool { return h != nil && (h.all || h.bits[piece]) }

// onHave notes a member's "have": all, some more pieces, or (an empty list) nothing.
func (t *transfers) onHave(peer *peerState, data []byte) {
	var packet struct {
		FileID string `json:"fileId"`
		All    bool   `json:"all"`
		Pieces *[]int `json:"pieces"`
	}
	if json.Unmarshal(data, &packet) != nil || packet.FileID == "" || len(packet.FileID) > 64 {
		return
	}
	t.engine.mu.Lock()
	switch {
	case packet.All:
		if peer.have[packet.FileID] != nil || len(peer.have) < maxHoldings {
			peer.have[packet.FileID] = &holding{all: true}
		}
	case packet.Pieces != nil && len(*packet.Pieces) == 0:
		delete(peer.have, packet.FileID)
	case packet.Pieces != nil && len(*packet.Pieces) <= pcp.MaxPieces:
		known := peer.have[packet.FileID]
		if known == nil && len(peer.have) < maxHoldings {
			known = &holding{bits: map[int]bool{}}
			peer.have[packet.FileID] = known
		}
		if known != nil && !known.all {
			for _, piece := range *packet.Pieces {
				if piece >= 0 && piece < pcp.MaxPieces {
					known.bits[piece] = true
				}
			}
		}
	}
	t.engine.mu.Unlock()
	t.kick()
}

// maxHoldings: more files than one member could reasonably claim to hold.
const maxHoldings = 20000

// onHaveRequest answers a member asking what this device holds of a file.
func (t *transfers) onHaveRequest(peer *peerState, data []byte) {
	var packet struct {
		FileID string `json:"fileId"`
	}
	if json.Unmarshal(data, &packet) != nil {
		return
	}
	if _, _, ok := t.localFile(packet.FileID); ok {
		_ = peer.peer.SendControl(map[string]any{"t": "have", "fileId": packet.FileID, "all": true})
	}
}

// source is one member a download takes pieces from.
type source struct {
	peer   *peerState
	whole  bool
	failed map[int]bool
	dead   bool
}

func (t *transfers) sourceHas(s *source, fileID string, piece int) bool {
	if s.dead || s.failed[piece] {
		return false
	}
	if s.whole {
		return true
	}
	t.engine.mu.Lock()
	defer t.engine.mu.Unlock()
	return s.peer.have[fileID].has(piece)
}

// partialState remembers, between attempts, which pieces of a partial file
// are already checked, so a retry does not read the whole file again.
type partialState struct {
	root string
	held []bool
}

// swarmDownload fetches entry's content into partial from every source at
// once: each takes the next piece it has that nobody has fetched or is
// fetching; a source that fails a piece leaves it to the others. Pieces
// already in partial (from an earlier attempt) are kept once checked.
func (t *transfers) swarmDownload(ctx context.Context, peers []*peerState, entry index.Entry, partial string) error {
	fileID := pcp.FileID(entry.Root)
	count := pcp.PieceCount(entry.Size, entry.PieceSize)
	var sources []*source
	for _, peer := range peers {
		if peer.peer.Relayed() && entry.Size > relayFileLimit {
			continue
		}
		t.engine.mu.Lock()
		whole := peer.roots[entry.Root] || peer.have[fileID] != nil && peer.have[fileID].all
		t.engine.mu.Unlock()
		sources = append(sources, &source{peer: peer, whole: whole, failed: map[int]bool{}})
	}
	if len(sources) == 0 {
		return errors.New("too large for a relayed connection")
	}
	// The piece list, from whoever answers first with one that matches the root.
	var hashes []string
	var lastErr error
	for _, s := range sources {
		list, err := t.requestManifest(ctx, s.peer, fileID)
		if err == nil {
			if root, rootErr := pcp.Root(list); rootErr == nil && root == entry.Root && len(list) == count {
				hashes = list
				break
			}
			err = errors.New("the piece list does not match the file")
		}
		lastErr = err
	}
	if hashes == nil {
		return lastErr
	}
	file, held, err := t.openPartial(partial, entry, hashes)
	if err != nil {
		return err
	}
	defer file.Close()
	defer t.noteProgress(partial, -1, 0)

	var mu sync.Mutex
	changed := sync.NewCond(&mu)
	inflight := map[int]bool{}
	missing := 0
	var got int64
	for piece, have := range held {
		if !have {
			missing++
		} else {
			got += pieceLength(entry, piece)
		}
	}
	t.noteProgress(partial, got, entry.Size)
	var failure error
	// pick: the next piece s can give; waits while a piece in flight elsewhere might come back.
	pick := func(s *source) (int, bool) {
		for {
			if missing == 0 || s.dead || ctx.Err() != nil {
				return 0, false
			}
			waiting := false
			for piece := 0; piece < count; piece++ {
				if held[piece] {
					continue
				}
				if inflight[piece] {
					waiting = true
					continue
				}
				if t.sourceHas(s, fileID, piece) {
					inflight[piece] = true
					return piece, true
				}
			}
			if !waiting {
				return 0, false // nothing this source can still give
			}
			changed.Wait()
		}
	}
	worker := func(s *source) {
		mu.Lock()
		defer mu.Unlock()
		for {
			piece, ok := pick(s)
			if !ok {
				return
			}
			relayed := s.peer.peer.Relayed()
			if relayed && t.engine.config.Relay.Left() <= 0 {
				s.dead = true
				failure = errRelayAllowance
				delete(inflight, piece)
				changed.Broadcast()
				return
			}
			mu.Unlock()
			data, err := t.requestPiece(ctx, s.peer, fileID, piece)
			if err == nil && relayed {
				t.engine.config.Relay.Add(len(data))
			}
			if err == nil && pcp.PieceHash(data) != hashes[piece] {
				err = fmt.Errorf("piece %d does not match its hash", piece)
			}
			if err == nil {
				_, err = file.WriteAt(data, int64(piece)*entry.PieceSize)
			}
			mu.Lock()
			delete(inflight, piece)
			if err != nil {
				failure = err
				s.failed[piece] = true
				if len(s.failed) >= 3 {
					s.dead = true // leave this member's pieces to the others
				}
			} else {
				held[piece] = true
				missing--
				got += int64(len(data))
				t.noteProgress(partial, got, entry.Size)
			}
			changed.Broadcast()
		}
	}
	// Sources: the members known now, and any that turn up holding the file
	// while it downloads (checked twice a second).
	active := 0
	ended := false
	known := map[string]bool{}
	addSource := func(s *source) {
		known[s.peer.peer.ID] = true
		lanes := piecesInFlight
		if s.whole && !s.peer.peer.Relayed() {
			lanes = piecesInFlight * 2
		}
		for lane := 0; lane < lanes; lane++ {
			active++
			go func() {
				worker(s)
				mu.Lock()
				active--
				changed.Broadcast()
				mu.Unlock()
			}()
		}
	}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	go func() {
		for {
			select {
			case <-ticker.C:
			case <-ctx.Done():
			}
			mu.Lock()
			changed.Broadcast()
			done := ended || missing == 0 || ctx.Err() != nil
			mu.Unlock()
			if done {
				return
			}
		}
	}()
	mu.Lock()
	for _, s := range sources {
		addSource(s)
	}
	for missing > 0 && ctx.Err() == nil {
		for _, s := range t.newSources(entry, known) {
			addSource(s)
		}
		if active == 0 {
			break
		}
		changed.Wait()
	}
	ended = true
	for active > 0 {
		changed.Wait()
	}
	mu.Unlock()
	if ctx.Err() != nil {
		t.remember(partial, entry.Root, held)
		return ctx.Err()
	}
	if missing > 0 {
		t.remember(partial, entry.Root, held)
		if failure == nil {
			failure = errors.New("no member online has the rest of the pieces")
		}
		return fmt.Errorf("%d of %d pieces still missing: %w", missing, count, failure)
	}
	t.remember(partial, "", nil)
	return file.Sync()
}

// newSources: members holding the content that a download does not use yet.
func (t *transfers) newSources(entry index.Entry, known map[string]bool) []*source {
	fileID := pcp.FileID(entry.Root)
	var list []*source
	for _, peer := range t.sources(entry.Root) {
		if known[peer.peer.ID] || peer.peer.Relayed() && entry.Size > relayFileLimit {
			continue
		}
		t.engine.mu.Lock()
		whole := peer.roots[entry.Root] || peer.have[fileID] != nil && peer.have[fileID].all
		t.engine.mu.Unlock()
		list = append(list, &source{peer: peer, whole: whole, failed: map[int]bool{}})
	}
	return list
}

func (t *transfers) remember(partial, root string, held []bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if root == "" {
		delete(t.partials, partial)
		return
	}
	t.partials[partial] = &partialState{root: root, held: append([]bool(nil), held...)}
}

// openPartial opens (or starts) the partial file and says which of its
// pieces already match: as remembered from the last attempt, or, after a
// restart, by reading and hashing what is there.
func (t *transfers) openPartial(partial string, entry index.Entry, hashes []string) (*os.File, []bool, error) {
	info, statErr := os.Stat(partial)
	file, err := os.OpenFile(partial, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, nil, err
	}
	hide(partial)
	held := make([]bool, len(hashes))
	usable := statErr == nil && info.Size() == entry.Size
	t.mu.Lock()
	remembered := t.partials[partial]
	t.mu.Unlock()
	switch {
	case !usable:
		if err := file.Truncate(entry.Size); err != nil {
			file.Close()
			return nil, nil, err
		}
	case remembered != nil && remembered.root == entry.Root && len(remembered.held) == len(hashes):
		copy(held, remembered.held)
	default:
		buffer := make([]byte, entry.PieceSize)
		for piece := range hashes {
			offset := int64(piece) * entry.PieceSize
			length := entry.PieceSize
			if offset+length > entry.Size {
				length = entry.Size - offset
			}
			if _, err := io.ReadFull(io.NewSectionReader(file, offset, length), buffer[:length]); err == nil &&
				pcp.PieceHash(buffer[:length]) == hashes[piece] {
				held[piece] = true
			}
		}
	}
	return file, held, nil
}

// pieceLength is the length of piece of entry's content.
func pieceLength(entry index.Entry, piece int) int64 {
	offset := int64(piece) * entry.PieceSize
	if offset+entry.PieceSize > entry.Size {
		return entry.Size - offset
	}
	return entry.PieceSize
}

// noteProgress keeps how much of a download into partial is here (done < 0:
// it ended).
func (t *transfers) noteProgress(partial string, done, total int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if done < 0 {
		delete(t.progress, partial)
		return
	}
	if t.progress == nil {
		t.progress = map[string][2]int64{}
	}
	t.progress[partial] = [2]int64{done, total}
}

// Progress is how far a download of path in a folder has come: done and
// total bytes, and whether one is queued or running (done is 0 until its
// pieces start arriving, and stays 0 for a download from storage).
func (e *Engine) Progress(folderID, path string) (done, total int64, wanted bool) {
	folder := e.folder(folderID)
	if folder == nil {
		return 0, 0, false
	}
	if !e.transfers.wanted(folder, path) {
		return 0, 0, false
	}
	partial := e.fullPath(folder, path) + index.PartialSuffix
	e.transfers.mu.Lock()
	defer e.transfers.mu.Unlock()
	if p, ok := e.transfers.progress[partial]; ok {
		return p[0], p[1], true
	}
	if job := e.transfers.jobs[jobKey(folder, path)]; job != nil {
		total = job.entry.Size
	}
	return 0, total, true
}
