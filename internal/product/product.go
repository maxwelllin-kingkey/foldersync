// Package product holds the user-visible name, in one place: it is a working
// title until the name is settled (see docs/FOLDER_SYNC.md §8).
package product

const (
	// Name is shown in the tray, windows, folders and the members list.
	Name = "FolderSync"
	// FolderName is the default folder the synced folders live under, in the user's profile.
	FolderName = "FolderSync"
	// AppDataName is the folder under %LOCALAPPDATA% that keeps settings and indexes.
	AppDataName = "FolderSync"
)
