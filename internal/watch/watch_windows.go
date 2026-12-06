//go:build windows

package watch

import (
	"context"
	"path/filepath"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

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
