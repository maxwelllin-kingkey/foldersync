//go:build linux

package watch

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// inotify watches one folder at a time, so every subfolder gets a watch of
// its own: those under root at the start, and each one made or moved in
// later (its contents are reported too, as they may have been written
// before the watch was there).
const mask = unix.IN_CREATE | unix.IN_DELETE | unix.IN_MODIFY | unix.IN_CLOSE_WRITE | unix.IN_ATTRIB |
	unix.IN_MOVED_FROM | unix.IN_MOVED_TO | unix.IN_DELETE_SELF | unix.IN_ONLYDIR | unix.IN_DONT_FOLLOW | unix.IN_EXCL_UNLINK

// Watch watches root until ctx ends, sending batches on the returned channel.
func Watch(ctx context.Context, root string) (<-chan Batch, error) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, err
	}
	// A non-blocking descriptor in an *os.File goes through the runtime's
	// poller: closing the file ends a read that is waiting.
	file := os.NewFile(uintptr(fd), "inotify")
	w := &watcher{fd: fd, root: root, dirs: map[int32]string{}}
	// The folder itself must be watchable; a subfolder that is not makes a rescan.
	if _, err := unix.InotifyAddWatch(fd, root, mask); err != nil {
		file.Close()
		return nil, err
	}
	raw := make(chan Batch, 64)
	if !w.addTree(root, nil) {
		raw <- Batch{Rescan: true}
	}
	go func() {
		<-ctx.Done()
		file.Close()
	}()
	go func() {
		defer close(raw)
		buffer := make([]byte, 64<<10)
		for {
			n, err := file.Read(buffer)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				if errors.Is(err, os.ErrClosed) {
					return
				}
				raw <- Batch{Rescan: true}
				time.Sleep(time.Second)
				continue
			}
			raw <- w.parse(buffer[:n])
		}
	}()
	return coalesce(ctx, raw), nil
}

type watcher struct {
	fd   int
	root string
	mu   sync.Mutex
	dirs map[int32]string // watch descriptor → folder, relative to root ("" is root)
}

// addTree watches dir and every folder under it (not following links);
// found collects the files and folders under dir (for a folder that came
// in after the start). It reports whether every folder could be watched.
func (w *watcher) addTree(dir string, found *[]string) bool {
	complete := true
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		relative, _ := filepath.Rel(w.root, path)
		relative = filepath.ToSlash(relative)
		if relative == "." {
			relative = ""
		}
		if found != nil && path != dir {
			*found = append(*found, relative)
		}
		if !entry.IsDir() {
			return nil
		}
		descriptor, err := unix.InotifyAddWatch(w.fd, path, mask)
		if err != nil {
			// Usually the system's limit on watches (fs.inotify.max_user_watches).
			complete = false
			return nil
		}
		w.mu.Lock()
		w.dirs[int32(descriptor)] = relative
		w.mu.Unlock()
		return nil
	})
	return complete
}

// parse reads inotify_event records: wd, mask, cookie, len, name (len bytes, NUL padded).
func (w *watcher) parse(buffer []byte) Batch {
	var batch Batch
	const header = unix.SizeofInotifyEvent
	for offset := 0; offset+header <= len(buffer); {
		event := (*unix.InotifyEvent)(unsafe.Pointer(&buffer[offset]))
		nameStart := offset + header
		nameEnd := nameStart + int(event.Len)
		if nameEnd > len(buffer) {
			break
		}
		name := string(buffer[nameStart:nameEnd])
		for len(name) > 0 && name[len(name)-1] == 0 {
			name = name[:len(name)-1]
		}
		offset = nameEnd
		if event.Mask&unix.IN_Q_OVERFLOW != 0 {
			batch.Rescan = true
			continue
		}
		w.mu.Lock()
		dir, known := w.dirs[event.Wd]
		if event.Mask&unix.IN_IGNORED != 0 {
			delete(w.dirs, event.Wd)
		}
		w.mu.Unlock()
		if !known || name == "" {
			continue
		}
		relative := name
		if dir != "" {
			relative = dir + "/" + name
		}
		batch.Paths = append(batch.Paths, relative)
		if event.Mask&unix.IN_ISDIR != 0 && event.Mask&(unix.IN_CREATE|unix.IN_MOVED_TO) != 0 {
			if !w.addTree(filepath.Join(w.root, filepath.FromSlash(relative)), &batch.Paths) {
				batch.Rescan = true
			}
		}
	}
	return batch
}
