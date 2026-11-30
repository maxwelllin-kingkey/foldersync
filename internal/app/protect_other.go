//go:build !windows

package app

import "errors"

// Protect / Unprotect: only Windows keeps a secret for its user; elsewhere no storage keys are kept.
func Protect(string) (string, error)   { return "", errors.New("no protected storage here") }
func ProtectForMachine(string) (string, error) { return "", errors.New("no protected storage here") }
func Unprotect(string) (string, error) { return "", errors.New("no protected storage here") }
