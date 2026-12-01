//go:build !windows

package engine

import "syscall"

const syscallEXDEV = syscall.EXDEV

func hide(string) {}

// errNotSameDevice: a rename to another file system (moveToTrash copies instead).
var errNotSameDevice error = syscallEXDEV
