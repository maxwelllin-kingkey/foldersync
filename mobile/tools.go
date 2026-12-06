//go:build tools

package foldersync

// gomobile bind needs golang.org/x/mobile in go.mod; this keeps it there.
import _ "golang.org/x/mobile/bind"
