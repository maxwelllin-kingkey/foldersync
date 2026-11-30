package index

import (
	"os"
	"path/filepath"
)

// Limit keeps this index to the given paths (a share link of a few files):
// only they are scanned, listed and served, and records of any other path
// are dropped. nil: the whole folder.
func (f *Folder) Limit(paths []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if paths == nil {
		f.only = nil
		return
	}
	f.only = map[string]bool{}
	for _, path := range paths {
		f.only[path] = true
	}
	for path := range f.Records {
		if !f.only[path] {
			delete(f.Records, path)
		}
	}
}

// Allowed: the path is part of this index (always, unless limited).
func (f *Folder) Allowed(path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.only == nil || f.only[path]
}

// Allow adds a path to a limited index (a conflict copy of a shared file).
func (f *Folder) Allow(path string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.only != nil {
		f.only[path] = true
	}
}

func (f *Folder) limited() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.only == nil {
		return nil
	}
	list := make([]string, 0, len(f.only))
	for path := range f.only {
		list = append(list, path)
	}
	return list
}

// scanLimited checks just the paths a limited index holds, without walking the folder.
func (s *scanner) scanLimited(paths []string) {
	for _, relative := range paths {
		full := filepath.Join(s.root, filepath.FromSlash(relative))
		if _, err := os.Lstat(full); err == nil {
			s.checkFile(full, relative)
		} else if known := s.folder.Get(relative); known != nil && !known.Deleted {
			s.checkGone(relative)
		}
	}
}
