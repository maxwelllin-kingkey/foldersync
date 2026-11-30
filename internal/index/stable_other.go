//go:build !windows

package index

import "io/fs"

// placeholderOnly: no cloud placeholders on this system.
func PlaceholderOnly(fs.FileInfo) bool { return false }

// writerHolds cannot be told on this system; the settle time alone decides.
func writerHolds(string) bool { return false }
