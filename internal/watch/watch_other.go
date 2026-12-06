//go:build !windows && !linux

package watch

import "context"

// Watch watches root until ctx ends, sending batches on the returned channel:
// here (the Mac) by comparing the folder's files now and then (poll.go).
func Watch(ctx context.Context, root string) (<-chan Batch, error) {
	return poll(ctx, root)
}
