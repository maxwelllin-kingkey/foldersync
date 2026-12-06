//go:build !windows

package report

import "runtime"

// osVersion: the system and the processor.
func osVersion() string {
	return runtime.GOOS + " " + runtime.GOARCH
}
