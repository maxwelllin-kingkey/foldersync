package index

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Limit keeps this index to the given paths (a share link of a few files,
// or what a phone chose to keep of a computer's folder): only they are
// scanned, listed and served, and records of any other path are dropped
// (not deleted: the other devices keep them), and returned. A path ending
// in "/" is a folder: everything under it. nil: the whole folder.
func (f *Folder) Limit(paths []string) (dropped []Record) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if paths == nil {
		f.only = nil
		return nil
	}
	f.only = map[string]bool{}
	for _, path := range paths {
		f.only[path] = true
	}
	for path, record := range f.Records {
		if !f.allowedLocked(path) {
			if !record.Deleted {
				dropped = append(dropped, *record)
			}
			delete(f.Records, path)
		}
	}
	return dropped
}

// Allowed: the path is part of this index (always, unless limited).
func (f *Folder) Allowed(path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.allowedLocked(path)
}

func (f *Folder) allowedLocked(path string) bool {
	if f.only == nil || f.only[path] {
		return true
	}
	for i := strings.IndexByte(path, '/'); i >= 0; {
		if f.only[path[:i+1]] {
			return true
		}
		next := strings.IndexByte(path[i+1:], '/')
		if next < 0 {
			break
		}
		i += next + 1
	}
	return false
}

// Allow adds a path to a limited index (a conflict copy of a shared file).
func (f *Folder) Allow(path string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.only != nil && !f.allowedLocked(path) {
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

// scanLimited checks just the paths a limited index holds, without walking
// the folder: each file, and each chosen folder's files. A file the index
// has that is no longer there is gone.
func (s *scanner) scanLimited(paths []string) {
	present := map[string]bool{}
	for _, relative := range paths {
		if dir, ok := strings.CutSuffix(relative, "/"); ok {
			root := filepath.Join(s.root, filepath.FromSlash(dir))
			_ = filepath.WalkDir(root, func(full string, entry fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return nil
				}
				if entry.IsDir() {
					if full != root && skipDir(entry) {
						return filepath.SkipDir
					}
					return nil
				}
				if inner, ok := s.relative(full); ok {
					present[inner] = true
					s.checkFile(full, inner)
				}
				return nil
			})
			continue
		}
		full := filepath.Join(s.root, filepath.FromSlash(relative))
		if _, err := os.Lstat(full); err == nil {
			present[relative] = true
			s.checkFile(full, relative)
		}
	}
	for _, known := range s.folder.All() {
		if !known.Deleted && !present[known.Path] {
			s.checkGone(known.Path)
		}
	}
}
