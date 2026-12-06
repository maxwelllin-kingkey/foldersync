package watch

import (
	"context"
	"io/fs"
	"path/filepath"
	"time"
)

// Without a notification API this build can use (the Mac's needs cgo), the
// folder's files are compared now and then: their size and time, never
// their contents. The interval follows how long a look takes (ten times
// that, at least two seconds), so a large folder is not walked constantly.
const pollAtLeast = 2 * time.Second

type seen struct {
	size int64
	time time.Time
	dir  bool
}

// poll watches root by looking at its files now and then (see Watch).
func poll(ctx context.Context, root string) (<-chan Batch, error) {
	before, err := look(root)
	if err != nil {
		return nil, err
	}
	raw := make(chan Batch, 4)
	go func() {
		defer close(raw)
		wait := pollAtLeast
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			started := time.Now()
			now, err := look(root)
			if err != nil {
				continue // the folder is away for a moment (a drive unplugged)
			}
			if took := 10 * time.Since(started); took > pollAtLeast {
				wait = took
			} else {
				wait = pollAtLeast
			}
			var batch Batch
			for path, entry := range now {
				if old, ok := before[path]; !ok || old != entry {
					batch.Paths = append(batch.Paths, path)
				}
			}
			for path := range before {
				if _, ok := now[path]; !ok {
					batch.Paths = append(batch.Paths, path)
				}
			}
			before = now
			if len(batch.Paths) > 0 {
				select {
				case raw <- batch:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return coalesce(ctx, raw), nil
}

// look lists the files and folders under root (not following links).
func look(root string) (map[string]seen, error) {
	out := map[string]seen{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if path == root {
				return err
			}
			return nil
		}
		if path == root {
			return nil
		}
		relative, _ := filepath.Rel(root, path)
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		item := seen{dir: entry.IsDir()}
		if !item.dir {
			item.size, item.time = info.Size(), info.ModTime()
		}
		out[filepath.ToSlash(relative)] = item
		return nil
	})
	return out, err
}
