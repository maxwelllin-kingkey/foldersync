//go:build !windows

package app

import (
	"encoding/base64"
	"errors"
	"strings"
)

// Protect / Unprotect: on Mac and Linux the storage secret is kept in the
// settings file, which only this user can read (0600, in a 0700 folder),
// like the command-line tools of the storage services keep theirs. It is
// encoded, not encrypted: the file's permissions are the protection.
const fileProtected = "file:"

func Protect(secret string) (string, error) {
	return fileProtected + base64.StdEncoding.EncodeToString([]byte(secret)), nil
}

func ProtectForMachine(secret string) (string, error) { return Protect(secret) }

func Unprotect(protected string) (string, error) {
	if !strings.HasPrefix(protected, fileProtected) {
		return "", errors.New("this secret was kept on another computer")
	}
	secret, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(protected, fileProtected))
	return string(secret), err
}
