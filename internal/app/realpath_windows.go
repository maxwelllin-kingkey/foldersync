//go:build windows

package app

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// realPath is where a folder really is: a subst or mapped drive letter, a
// junction or symbolic link on the way, and a short (8.3) name all resolve
// to the one path, so two names for the same folder compare equal. A path
// that cannot be opened is only cleaned.
func realPath(path string) string {
	path = filepath.Clean(path)
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return path
	}
	handle, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return path
	}
	defer windows.CloseHandle(handle)
	buffer := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetFinalPathNameByHandle(handle, &buffer[0], uint32(len(buffer)), fileNameNormalized|volumeNameDOS)
	if err != nil || n == 0 || int(n) > len(buffer) {
		return path
	}
	final := windows.UTF16ToString(buffer[:n])
	switch {
	case strings.HasPrefix(final, `\\?\UNC\`):
		final = `\\` + final[len(`\\?\UNC\`):]
	case strings.HasPrefix(final, `\\?\`):
		final = final[len(`\\?\`):]
	}
	return filepath.Clean(final)
}

// GetFinalPathNameByHandle flags: the normalized name, with a drive letter.
const (
	fileNameNormalized = 0x0
	volumeNameDOS      = 0x0
)
