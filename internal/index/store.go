package index

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// Record is an entry as this device keeps it: the wire entry plus the local
// sequence number of its last change, so another device can ask for
// "everything since n".
type Record struct {
	Entry
	Seq uint64 `json:"seq"`
	// LocalMtime is the file's modification time on this disk when it was last
	// hashed or written: an unchanged size and time skip hashing again.
	LocalMtime int64 `json:"localMtime,omitempty"`
}

// Folder is one synced folder's index on this device.
type Folder struct {
	ID      string             `json:"id"`
	Name    string             `json:"name"`
	Seq     uint64             `json:"seq"`
	Records map[string]*Record `json:"records"`
	// Seen is, per remote device, the highest of its sequence numbers merged here.
	Seen map[string]uint64 `json:"seen"`

	mu       sync.Mutex
	file     string
	observed map[string]observation
	busy     map[string]int
	only     map[string]bool
	sendOnly bool
}

// SendOnly marks a folder this device only sends (a phone's photos): a file
// missing here is not a deletion (freeing space on the phone keeps the
// copies elsewhere), and hidden files and folders are left out (the system's
// thumbnails, and photos still being saved or already in its trash).
func (f *Folder) SendOnly(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sendOnly = on
}

func (f *Folder) isSendOnly() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sendOnly
}

// SetBusy marks a path the engine is about to write (a download on its way,
// a conflict copy being made): while busy, its absence on disk is not a
// deletion. Calls nest; each true needs a false.
func (f *Folder) SetBusy(path string, busy bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.busy == nil {
		f.busy = map[string]int{}
	}
	if busy {
		f.busy[path]++
	} else if f.busy[path] > 1 {
		f.busy[path]--
	} else {
		delete(f.busy, path)
	}
}

func (f *Folder) isBusy(path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.busy[path] > 0
}

// Open loads the index kept at file, or starts an empty one.
func Open(file, id, name string) (*Folder, error) {
	folder := &Folder{ID: id, Name: name, Records: map[string]*Record{}, Seen: map[string]uint64{}, file: file}
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return folder, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, folder); err != nil {
		return nil, err
	}
	if folder.Records == nil {
		folder.Records = map[string]*Record{}
	}
	if folder.Seen == nil {
		folder.Seen = map[string]uint64{}
	}
	folder.file = file
	return folder, nil
}

// Save writes the index atomically (a temporary file, then a rename).
func (f *Folder) Save() error {
	f.mu.Lock()
	data, err := json.Marshal(f)
	f.mu.Unlock()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.file), 0o700); err != nil {
		return err
	}
	temporary := f.file + ".tmp"
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, f.file)
}

// Get returns a copy of the record at path, or nil.
func (f *Folder) Get(path string) *Record {
	f.mu.Lock()
	defer f.mu.Unlock()
	record, ok := f.Records[path]
	if !ok {
		return nil
	}
	copied := *record
	copied.Version = record.Version.Clone()
	return &copied
}

// Put stores an entry as changed now, under a new sequence number.
func (f *Folder) Put(entry Entry, localMtime int64) Record {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Seq++
	record := &Record{Entry: entry, Seq: f.Seq, LocalMtime: localMtime}
	record.Version = entry.Version.Clone()
	f.Records[entry.Path] = record
	return *record
}

// Since lists the entries changed after seq, in sequence order.
func (f *Folder) Since(seq uint64) ([]Entry, uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	records := make([]*Record, 0)
	for _, record := range f.Records {
		if record.Seq > seq {
			records = append(records, record)
		}
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Seq < records[j].Seq })
	entries := make([]Entry, len(records))
	for i, record := range records {
		entries[i] = record.Entry
		entries[i].Version = record.Version.Clone()
	}
	return entries, f.Seq
}

// All lists every record (deletions included), by path.
func (f *Folder) All() []Record {
	f.mu.Lock()
	defer f.mu.Unlock()
	records := make([]Record, 0, len(f.Records))
	for _, record := range f.Records {
		copied := *record
		copied.Version = record.Version.Clone()
		records = append(records, copied)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Path < records[j].Path })
	return records
}

// SeenFrom / MarkSeen track how far another device's changes have been merged.
func (f *Folder) SeenFrom(device string) uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Seen[device]
}

// ForgetSeen: the next exchange with each device takes its whole index again.
func (f *Folder) ForgetSeen() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Seen = map[string]uint64{}
}

func (f *Folder) MarkSeen(device string, seq uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if seq > f.Seen[device] {
		f.Seen[device] = seq
	}
}
