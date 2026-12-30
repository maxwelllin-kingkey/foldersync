package engine

import "time"

// Shell shows sync state where the user looks at files (File Explorer, via
// the Cloud Files API on Windows). Every method is best effort: a failure
// changes what is shown, never what is synced.
type Shell interface {
	// Prepare is called once per folder before it is watched.
	Prepare(folder FolderConfig) error
	// Coming: a file from another device is on its way to full; show it now
	// as not yet synced (nothing happens if a file is already there).
	Coming(folder FolderConfig, full string, size int64, modified time.Time)
	// Gone: a file that was only announced will not come after all.
	Gone(folder FolderConfig, full string)
	// Synced: the file at full is (true) or is not (false) the same on the other devices.
	Synced(folder FolderConfig, full string, synced bool)
}

type noShell struct{}

func (noShell) Prepare(FolderConfig) error                         { return nil }
func (noShell) Coming(FolderConfig, string, int64, time.Time)      {}
func (noShell) Gone(FolderConfig, string)                          {}
func (noShell) Synced(FolderConfig, string, bool)                  {}
