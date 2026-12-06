//go:build windows

package app

import "golang.org/x/sys/windows"

// DiskFree is the space left (bytes) on the drive holding path.
func DiskFree(path string) (int64, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var free, total, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(name, &free, &total, &totalFree); err != nil {
		return 0, err
	}
	return int64(free), nil
}
