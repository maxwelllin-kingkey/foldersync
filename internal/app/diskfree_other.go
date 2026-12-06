//go:build !windows

package app

import "golang.org/x/sys/unix"

// DiskFree is the space left (bytes) on the file system holding path.
func DiskFree(path string) (int64, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return 0, err
	}
	return int64(stat.Bavail) * int64(stat.Bsize), nil
}
