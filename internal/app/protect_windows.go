//go:build windows

package app

import (
	"encoding/base64"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Protect encrypts a secret for this Windows account (DPAPI): only this
// user on this computer can read it back, and only while signed in.
func Protect(secret string) (string, error) { return protect(secret, 0) }

// ProtectForMachine encrypts a secret for this computer (DPAPI, machine
// scope): readable by programs on this computer, before anyone signs in
// too. The settings file it is kept in is readable by its user only.
func ProtectForMachine(secret string) (string, error) {
	return protect(secret, 0x4 /* CRYPTPROTECT_LOCAL_MACHINE */)
}

func protect(secret string, scope uint32) (string, error) {
	in := []byte(secret)
	input := windows.DataBlob{Size: uint32(len(in))}
	if len(in) > 0 {
		input.Data = &in[0]
	}
	var output windows.DataBlob
	if err := windows.CryptProtectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN|scope, &output); err != nil {
		return "", err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(output.Data)))
	return base64.StdEncoding.EncodeToString(unsafe.Slice(output.Data, output.Size)), nil
}

// Unprotect reads back a secret Protect made.
func Unprotect(protected string) (string, error) {
	in, err := base64.StdEncoding.DecodeString(protected)
	if err != nil || len(in) == 0 {
		return "", windows.ERROR_INVALID_DATA
	}
	input := windows.DataBlob{Size: uint32(len(in)), Data: &in[0]}
	var output windows.DataBlob
	if err := windows.CryptUnprotectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output); err != nil {
		return "", err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(output.Data)))
	return string(unsafe.Slice(output.Data, output.Size)), nil
}
