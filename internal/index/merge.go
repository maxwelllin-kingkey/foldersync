package index

import "time"

// Action is what to do with a remote entry against the local one at the same path.
type Action int

const (
	// Keep: nothing to do (ours is the same or newer; the other device will take ours).
	Keep Action = iota
	// Take: adopt the remote entry (download its content, or delete ours).
	Take
	// MergeOnly: same content or both deleted, only the version vectors differ.
	MergeOnly
	// Conflict: both changed the content apart. The remote becomes the file at
	// the path and ours is kept as a conflict copy, or the reverse; Decision.KeepOursAsCopy says which.
	Conflict
)

// Decision is the result of Decide.
type Decision struct {
	Action Action
	// Version is the version the path ends up with.
	Version Version
	// Winner is the entry that ends up at the path (for Take and Conflict).
	Winner Entry
	// CopyOurs: on Conflict, our content moves to a conflict copy (and the remote takes the path);
	// otherwise the remote content is written as the conflict copy and ours stays.
	CopyOurs bool
	// Copy is the conflict copy's entry: the losing content under ConflictPath, named
	// from the losing edit's author and time so every device makes the same one.
	Copy Entry
}

// Decide compares the local entry (nil when the path is unknown here) with a
// remote one. Every device applies the same rules to the same pair and so
// ends with the same files.
func Decide(local *Entry, remote Entry) Decision {
	if local == nil {
		if remote.Deleted {
			// A deletion of something we never had: remember it so we don't resurrect it.
			return Decision{Action: MergeOnly, Version: remote.Version.Clone(), Winner: remote}
		}
		return Decision{Action: Take, Version: remote.Version.Clone(), Winner: remote}
	}
	switch Compare(remote.Version, local.Version) {
	case Equal, Older:
		return Decision{Action: Keep, Version: local.Version.Clone(), Winner: *local}
	case Newer:
		if local.SameContent(remote) {
			return Decision{Action: MergeOnly, Version: remote.Version.Clone(), Winner: remote}
		}
		return Decision{Action: Take, Version: remote.Version.Clone(), Winner: remote}
	}
	// Concurrent.
	merged := Merge(local.Version, remote.Version)
	if local.SameContent(remote) {
		winner := *local
		winner.Version = merged
		return Decision{Action: MergeOnly, Version: merged, Winner: winner}
	}
	// A change beats a deletion: nothing someone edited is lost to someone else's delete.
	// Ours stays with the merged version; the deleting device takes ours (below) with the same.
	if remote.Deleted {
		winner := *local
		winner.Version = merged
		return Decision{Action: MergeOnly, Version: merged, Winner: winner}
	}
	if local.Deleted {
		winner := remote
		winner.Version = merged
		return Decision{Action: Take, Version: merged, Winner: winner}
	}
	// Both edited: the same pick on every device, by the content root.
	remoteWins := remote.Root > local.Root
	winner := *local
	if remoteWins {
		winner = remote
	}
	winner.Version = merged
	loser := remote
	if remoteWins {
		loser = *local
	}
	conflictCopy := loser
	conflictCopy.Path = ConflictPath(loser.Path, loser.By, time.UnixMilli(loser.Mtime).UTC())
	conflictCopy.Version = loser.Version.Clone()
	return Decision{Action: Conflict, Version: merged, Winner: winner, CopyOurs: remoteWins, Copy: conflictCopy}
}
