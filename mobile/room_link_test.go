package foldersync

import (
	"testing"

	"streaming-cdn-sync/internal/app"
)

func TestRoomOfWhatWasEntered(t *testing.T) {
	code := app.NewRoomCode()
	for entered, want := range map[string]string{
		code:               code,
		"  " + code + "  ": code,
		"https://example.test/foldersync/" + code:                  code,
		"https://example.test/foldersync/app/" + code:              code,
		"https://example.test/foldersync/app/" + code + "?from=qr": code,
		"https://example.test/foldersync/s/" + code:                "",
		"https://example.test/other/" + code:                       "",
		"https://example.test/foldersync/app/":                     "",
		"not a code":                                               "",
	} {
		if got := RoomOf(entered); got != want {
			t.Errorf("RoomOf(%q) = %q, want %q", entered, got, want)
		}
	}
}
