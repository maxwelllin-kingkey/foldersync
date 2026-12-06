// Package watch reports changes under a folder (and its subfolders) as
// relative paths to check: through ReadDirectoryChangesW on Windows, inotify
// on Linux, and elsewhere (the Mac) by comparing the folder's files now and
// then. It never hashes or reads files itself: a large copy raises
// thousands of notifications, and each only names a path, collected into
// one batch every Quiet interval.
package watch

import (
	"context"
	"sort"
	"time"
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
