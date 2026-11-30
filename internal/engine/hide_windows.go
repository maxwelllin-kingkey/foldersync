//go:build windows

package engine

import "golang.org/x/sys/windows"

// hide keeps a partial download out of sight in File Explorer.
func hide(path string) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	attributes, err := windows.GetFileAttributes(name)
	if err != nil {
		return
	}
	_ = windows.SetFileAttributes(name, attributes|windows.FILE_ATTRIBUTE_HIDDEN)
}
