//go:build !windows

package app

import "os"

// systemFolders are folders that cannot be synced: the system's own, and
// the folders where programs keep their settings and caches (this app's own
// included).
func systemFolders() []string {
	folders := []string{"/bin", "/boot", "/dev", "/etc", "/lib", "/lib32", "/lib64", "/opt", "/proc", "/root", "/run", "/sbin", "/snap", "/sys", "/usr", "/var",
		"/System", "/Library", "/Applications", "/private", "/cores"}
	if config, err := os.UserConfigDir(); err == nil {
		folders = append(folders, config)
	}
	if cache, err := os.UserCacheDir(); err == nil {
		folders = append(folders, cache)
	}
	if home, err := os.UserHomeDir(); err == nil {
		folders = append(folders, home+"/.local", home+"/Library")
	}
	return folders
}
