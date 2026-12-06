//go:build linux

package index

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// recentWrite: only a file changed this recently can still be being
// written; older ones are taken as they are, without looking at processes.
const recentWrite = time.Minute

// writerHolds reports whether a program (of this account; others' are not
// visible) has the file open for writing, as a copy or a download in progress
// does: one of the processes in /proc has a descriptor naming the file whose
// flags allow writing.
func writerHolds(full string) bool {
	info, err := os.Stat(full)
	if err != nil || time.Since(info.ModTime()) > recentWrite {
		return false
	}
	resolved, err := filepath.EvalSymlinks(full)
	if err != nil {
		resolved = full
	}
	processes, err := os.ReadDir("/proc")
	if err != nil {
		return false
	}
	for _, process := range processes {
		if _, err := strconv.Atoi(process.Name()); err != nil {
			continue
		}
		dir := filepath.Join("/proc", process.Name())
		descriptors, err := os.ReadDir(filepath.Join(dir, "fd"))
		if err != nil {
			continue
		}
		for _, descriptor := range descriptors {
			target, err := os.Readlink(filepath.Join(dir, "fd", descriptor.Name()))
			if err != nil || (target != full && target != resolved) {
				continue
			}
			if writable(filepath.Join(dir, "fdinfo", descriptor.Name())) {
				return true
			}
		}
	}
	return false
}

// writable: the descriptor's flags (octal, in fdinfo) open it for writing.
func writable(fdinfo string) bool {
	data, err := os.ReadFile(fdinfo)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, "flags:"); ok {
			flags, err := strconv.ParseUint(strings.TrimSpace(value), 8, 64)
			return err == nil && flags&3 != 0 // O_WRONLY or O_RDWR
		}
	}
	return false
}
