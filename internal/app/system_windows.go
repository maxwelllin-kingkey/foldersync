//go:build windows

package app

import "os"

// systemFolders are folders that cannot be synced (Windows itself, programs,
// and the app data folders, this app's own included).
func systemFolders() []string {
	return []string{os.Getenv("SystemRoot"), os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramData"), os.Getenv("LOCALAPPDATA"), os.Getenv("APPDATA")}
}
