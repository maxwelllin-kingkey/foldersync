//go:build !windows

package app

import "path/filepath"

// realPath is where a folder really is: symbolic links on the way resolved,
// so two names for the same folder compare equal.
func realPath(path string) string {
	path = filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}
