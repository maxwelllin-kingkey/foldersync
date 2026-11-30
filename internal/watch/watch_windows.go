//go:build windows

// Package watch reports changes under a folder (and its subfolders) as
// relative paths to check, through ReadDirectoryChangesW. It never hashes or
// reads files itself: a large copy raises thousands of notifications, and
// each only names a path, collected into one batch every Quiet interval.
package watch

import (
	"context"
	"path/filepath"
	"sort"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Batch is what changed since the last one: paths to check, or Rescan when
// the system dropped notifications (its buffer filled) and only a full scan
// can tell what happened.
type Batch struct {
	Paths  []string
	Rescan bool
}

// Quiet is how long notifications are gathered before a batch goes out.
const Quiet = 150 * time.Millisecond

const filter = windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_DIR_NAME |
	windows.FILE_NOTIFY_CHANGE_SIZE | windows.FILE_NOTIFY_CHANGE_LAST_WRITE

// Watch watches root until ctx ends, sending batches on the returned channel.
func Watch(ctx context.Context, root string) (<-chan Batch, error) {
	name, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(name, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, err
	}
	raw := make(chan Batch, 64)
	go func() {
		<-ctx.Done()
		// Ends the blocking read below.
		_ = windows.CancelIoEx(handle, nil)
	}()
	go func() {
		defer close(raw)
		defer windows.CloseHandle(handle)
		buffer := make([]byte, 64<<10)
		for ctx.Err() == nil {
			var read uint32
			err := windows.ReadDirectoryChanges(handle, &buffer[0], uint32(len(buffer)), true, filter, &read, nil, 0)
			if ctx.Err() != nil {
				return
			}
			if err != nil || read == 0 {
				// Overflow (read 0) or a failed read: the notifications are lost; rescan.
				raw <- Batch{Rescan: true}
				if err != nil {
					time.Sleep(time.Second)
				}
				continue
			}
			raw <- Batch{Paths: parse(buffer[:read])}
		}
	}()
	return coalesce(ctx, raw), nil
}

// parse reads FILE_NOTIFY_INFORMATION records: next offset, action, name length, name (UTF-16).
func parse(buffer []byte) []string {
	var paths []string
	offset := uint32(0)
	for {
		if int(offset)+12 > len(buffer) {
			break
		}
		record := (*windows.FileNotifyInformation)(unsafe.Pointer(&buffer[offset]))
		length := record.FileNameLength / 2
		start := int(offset) + 12
		if start+int(record.FileNameLength) > len(buffer) {
			break
		}
		units := unsafe.Slice((*uint16)(unsafe.Pointer(&buffer[start])), length)
		paths = append(paths, filepath.ToSlash(string(utf16.Decode(units))))
		if record.NextEntryOffset == 0 {
			break
		}
		offset += record.NextEntryOffset
	}
	return paths
}

// coalesce gathers notifications for Quiet after the first, de-duplicated:
// a large copy's endless writes to one file become one path per batch.
func coalesce(ctx context.Context, raw <-chan Batch) <-chan Batch {
	out := make(chan Batch, 4)
	go func() {
		defer close(out)
		for {
			first, ok := <-raw
			if !ok {
				return
			}
			pending := map[string]bool{}
			rescan := first.Rescan
			for _, path := range first.Paths {
				pending[path] = true
			}
			timer := time.NewTimer(Quiet)
		gather:
			for {
				select {
				case next, ok := <-raw:
					if !ok {
						break gather
					}
					rescan = rescan || next.Rescan
					for _, path := range next.Paths {
						pending[path] = true
					}
				case <-timer.C:
					break gather
				case <-ctx.Done():
					timer.Stop()
					return
				}
			}
			timer.Stop()
			batch := Batch{Rescan: rescan}
			for path := range pending {
				batch.Paths = append(batch.Paths, path)
			}
			sort.Strings(batch.Paths)
			select {
			case out <- batch:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out
}
