package index

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"streaming-cdn-sync/internal/pcp"
)

// PartialSuffix marks a download in progress; such files are never indexed.
const PartialSuffix = ".dropsync-part"

// Ignored: files every sync tool leaves alone (editor locks, shell caches,
// our own partial downloads).
func Ignored(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, PartialSuffix) || strings.HasPrefix(name, "~$") || lower == "thumbs.db" ||
		lower == "desktop.ini" || lower == ".ds_store" || strings.HasSuffix(lower, ".tmp")
}

// ScanResult is what a scan changed.
type ScanResult struct {
	Changed []Record
	// Unsettled counts files still being written (or still missing for less
	// than the settle time): check them again after the settle time.
	Unsettled int
}

// Incoming is a file seen on disk that is not in the index yet (or changed),
// still being written: other devices can show it as on its way.
type Incoming struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// observation is how a changed file looked when first seen. It is indexed
// only once it has looked the same for the settle time and no program holds
// it open for writing: a large file being copied in changes for minutes and
// is hashed once, when the copy is done, not at every write. An ordinary
// save holds still at once and is taken in after the settle time alone.
type observation struct {
	size, mtime int64
	since       time.Time
}

type scanner struct {
	folder             *Folder
	root               string
	device, deviceName string
	settle             time.Duration
	now                time.Time
	result             ScanResult
}

// Scan walks the whole folder: new or edited files (by size and time, then
// by content) and files that are gone (as deletions). device names this
// device in version vectors; deviceName goes into "by". A change is taken in
// only after it has held still for settle (0: at once) and no program is
// writing the file. The watcher calls ScanPaths for single changes; a full
// scan runs at start and now and then, for whatever a watcher missed.
func (f *Folder) Scan(root, device, deviceName string, settle time.Duration) (ScanResult, error) {
	s := f.scanner(root, device, deviceName, settle)
	if paths := f.limited(); paths != nil {
		s.scanLimited(paths)
		return s.result, nil
	}
	present := map[string]bool{}
	sendOnly := f.isSendOnly()
	err := filepath.WalkDir(root, func(full string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil // unreadable: skip, try again next scan
		}
		if entry.IsDir() {
			if full != root && (skipDir(entry) || sendOnly && strings.HasPrefix(entry.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if relative, ok := s.relative(full); ok {
			present[relative] = true
			s.checkFile(full, relative)
		}
		return nil
	})
	if err != nil {
		return s.result, err
	}
	for _, known := range f.All() {
		if !known.Deleted && !present[known.Path] {
			s.checkGone(known.Path)
		}
	}
	return s.result, nil
}

// ScanPaths checks only the given paths (relative, "/"-separated), as the
// watcher reports them: a file is checked, a directory walked, a missing
// path taken as gone together with everything the index has under it.
func (f *Folder) ScanPaths(root string, paths []string, device, deviceName string, settle time.Duration) ScanResult {
	s := f.scanner(root, device, deviceName, settle)
	for _, relative := range paths {
		full := filepath.Join(root, filepath.FromSlash(relative))
		info, err := os.Lstat(full)
		switch {
		case err == nil && info.IsDir():
			_ = filepath.WalkDir(full, func(inner string, entry fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return nil
				}
				if entry.IsDir() {
					if inner != full && skipDir(entry) {
						return filepath.SkipDir
					}
					return nil
				}
				if innerRelative, ok := s.relative(inner); ok {
					s.checkFile(inner, innerRelative)
				}
				return nil
			})
		case err == nil:
			if clean, ok := s.relative(full); ok {
				s.checkFile(full, clean)
			}
		default:
			prefix := relative + "/"
			for _, known := range f.All() {
				if !known.Deleted && (known.Path == relative || strings.HasPrefix(known.Path, prefix)) {
					if _, statErr := os.Lstat(filepath.Join(root, filepath.FromSlash(known.Path))); statErr != nil {
						s.checkGone(known.Path)
					}
				}
			}
		}
	}
	return s.result
}

// Incoming lists files seen changing but not taken in yet.
func (f *Folder) Incoming() []Incoming {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := make([]Incoming, 0, len(f.observed))
	for path, seen := range f.observed {
		if seen.size >= 0 {
			list = append(list, Incoming{Path: path, Size: seen.size})
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Path < list[j].Path })
	return list
}

// hidden: a part of the path starts with a dot.
func hidden(relative string) bool {
	for _, part := range strings.Split(relative, "/") {
		if strings.HasPrefix(part, ".") {
			return true
		}
	}
	return false
}

func skipDir(entry fs.DirEntry) bool {
	return strings.HasPrefix(entry.Name(), ".drop-sync") || entry.Type()&fs.ModeSymlink != 0
}

func (f *Folder) scanner(root, device, deviceName string, settle time.Duration) *scanner {
	f.mu.Lock()
	if f.observed == nil {
		f.observed = map[string]observation{}
	}
	f.mu.Unlock()
	return &scanner{folder: f, root: root, device: device, deviceName: deviceName, settle: settle, now: time.Now()}
}

// relative is the index path of a file on disk, if it is one that is shared.
func (s *scanner) relative(full string) (string, bool) {
	if Ignored(filepath.Base(full)) {
		return "", false
	}
	relative, err := filepath.Rel(s.root, full)
	if err != nil {
		return "", false
	}
	relative = filepath.ToSlash(relative)
	if _, err := CleanPath(relative); err != nil {
		return "", false // a name no other device could write; not shared
	}
	if s.folder.isSendOnly() && hidden(relative) {
		return "", false
	}
	if !s.folder.Allowed(relative) {
		return "", false // not one of the files this index is limited to
	}
	return relative, true
}

// settled: the path has looked the same for the settle time; otherwise note how it looks now.
func (s *scanner) settled(relative string, size, mtime int64) bool {
	f := s.folder
	f.mu.Lock()
	defer f.mu.Unlock()
	seen, ok := f.observed[relative]
	if !ok || seen.size != size || seen.mtime != mtime {
		f.observed[relative] = observation{size: size, mtime: mtime, since: s.now}
		return s.settle == 0
	}
	return s.now.Sub(seen.since) >= s.settle
}

func (s *scanner) forget(relative string) {
	s.folder.mu.Lock()
	delete(s.folder.observed, relative)
	s.folder.mu.Unlock()
}

func (s *scanner) checkFile(full, relative string) {
	f := s.folder
	info, err := os.Lstat(full)
	if err != nil || !info.Mode().IsRegular() || PlaceholderOnly(info) {
		return
	}
	mtime := info.ModTime().UnixMilli()
	known := f.Get(relative)
	if known != nil && !known.Deleted && known.Size == info.Size() && known.LocalMtime == mtime {
		s.forget(relative)
		return
	}
	if !s.settled(relative, info.Size(), mtime) || writerHolds(full) {
		s.result.Unsettled++
		return
	}
	content, err := hashFile(full, info.Size())
	if err != nil {
		s.result.Unsettled++
		return // in use or vanished mid-scan: next time
	}
	// Changed while it was being read: what was hashed is not what is on disk.
	if after, err := os.Stat(full); err != nil || after.Size() != info.Size() || after.ModTime().UnixMilli() != mtime {
		s.forget(relative)
		s.result.Unsettled++
		return
	}
	s.forget(relative)
	if known != nil && !known.Deleted && known.Root == content.Root {
		// Touched, not changed: remember the new time so it is not hashed again.
		f.mu.Lock()
		f.Records[relative].LocalMtime = mtime
		f.mu.Unlock()
		return
	}
	var version Version
	if known != nil {
		version = known.Version
	}
	record := f.Put(Entry{
		Path: relative, Size: content.Size, Mtime: mtime, Root: content.Root, PieceSize: content.PieceSize,
		Version: Bump(version, s.device), By: s.deviceName,
	}, mtime)
	s.result.Changed = append(s.result.Changed, record)
}

// checkGone records a deletion once the file has stayed gone for the settle
// time: a file saved by writing a new copy and renaming it over the old one
// is briefly missing, and that is not a deletion.
func (s *scanner) checkGone(relative string) {
	if s.folder.isBusy(relative) {
		return
	}
	if !s.settled(relative, -1, -1) {
		s.result.Unsettled++
		return
	}
	s.forget(relative)
	known := s.folder.Get(relative)
	if known == nil || known.Deleted || s.folder.isSendOnly() {
		return
	}
	record := s.folder.Put(Entry{Path: relative, Deleted: true, Version: Bump(known.Version, s.device), By: s.deviceName}, 0)
	s.result.Changed = append(s.result.Changed, record)
}

func hashFile(full string, size int64) (pcp.Content, error) {
	file, err := os.Open(full)
	if err != nil {
		return pcp.Content{}, err
	}
	defer file.Close()
	return pcp.HashReader(file, size)
}

// HashFile is the content of a file on disk (for the engine's checks after writing).
func HashFile(full string) (pcp.Content, error) {
	info, err := os.Stat(full)
	if err != nil {
		return pcp.Content{}, err
	}
	return hashFile(full, info.Size())
}
