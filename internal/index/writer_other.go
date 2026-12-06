//go:build !windows && !linux

package index

// writerHolds cannot be told cheaply on this system (the Mac); the settle
// time alone decides.
func writerHolds(string) bool { return false }
