//go:build !windows

package index

import "io/fs"

// placeholderOnly: no cloud placeholders on this system.
func PlaceholderOnly(fs.FileInfo) bool { return false }
