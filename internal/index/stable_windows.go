//go:build windows

package index

import (
	"io/fs"
	"syscall"

	"golang.org/x/sys/windows"
)

// placeholderOnly: a cloud placeholder whose content is not on this disk yet
// (a file from another device on its way). It is not a local file: reading
// it would only ask for the content.
func PlaceholderOnly(info fs.FileInfo) bool {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return false
	}
	const recallOnDataAccess = 0x400000
	return data.FileAttributes&(recallOnDataAccess|windows.FILE_ATTRIBUTE_OFFLINE) != 0
}

// writerHolds reports whether another program has the file open for writing,
// as a copy or a download in progress does: opening it while denying writers
// then fails with a sharing violation.
func writerHolds(full string) bool {
	name, err := windows.UTF16PtrFromString(full)
	if err != nil {
		return false
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return err == windows.ERROR_SHARING_VIOLATION || err == windows.ERROR_LOCK_VIOLATION
	}
	windows.CloseHandle(handle)
	return false
}
