//go:build windows

package report

import (
	"fmt"
	"runtime"

	"golang.org/x/sys/windows"
)

// osVersion: "Windows 10.0.26100 amd64".
func osVersion() string {
	info := windows.RtlGetVersion()
	return fmt.Sprintf("Windows %d.%d.%d %s", info.MajorVersion, info.MinorVersion, info.BuildNumber, runtime.GOARCH)
}
