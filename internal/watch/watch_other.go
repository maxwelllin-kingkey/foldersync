//go:build !windows

package watch

import (
	"context"
	"errors"
	"time"
)

// Batch is what changed since the last one (see watch_windows.go).
type Batch struct {
	Paths  []string
	Rescan bool
}

// Quiet is how long notifications are gathered before a batch goes out.
const Quiet = 150 * time.Millisecond

// Watch is Windows only for now; elsewhere the engine scans on a timer.
func Watch(context.Context, string) (<-chan Batch, error) {
	return nil, errors.New("watch: not supported on this system")
}
