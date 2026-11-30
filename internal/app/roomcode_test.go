package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The same vectors as tests/room-code.test.ts: the web pages, the service
// and this program must agree on every check.
var roomVectors = map[string]string{
	"abcdefghjk":                       "9r",
	"hvteyfkjey":                       "fq",
	"aaaaaaaaaaaaaaaaaaaa":             "xa",
	"test1234":                         "bg",
	"0123456789abcdefghijklmnopqrstuv": "9q",
}

func TestRoomCheckVectors(t *testing.T) {
	for body, check := range roomVectors {
		if got := RoomCheck(body); got != check {
			t.Errorf("RoomCheck(%q) = %q, want %q", body, got, check)
		}
		if !ValidRoom(body + check) {
			t.Errorf("%q should be valid", body+check)
		}
	}
}

func TestRoomCheckCatchesTypos(t *testing.T) {
	for n := 0; n < 200; n++ {
		code := NewRoomCode()
		if len(code) != 12 || !ValidRoom(code) {
			t.Fatalf("new code %q", code)
		}
		body := []byte(code[:10])
		for i := range body {
			original := body[i]
			for j := 0; j < len(roomAlphabet); j++ {
				if roomAlphabet[j] == original {
					continue
				}
				body[i] = roomAlphabet[j]
				if ValidRoom(string(body) + code[10:]) {
					t.Fatalf("%q with %q at %d passed", code, roomAlphabet[j], i)
				}
			}
			body[i] = original
			if i+1 < len(body) && body[i] != body[i+1] {
				body[i], body[i+1] = body[i+1], body[i]
				if ValidRoom(string(body) + code[10:]) {
					t.Fatalf("%q with %d and %d swapped passed", code, i, i+1)
				}
				body[i], body[i+1] = body[i+1], body[i]
			}
		}
	}
}

func TestOldRoomCodesMove(t *testing.T) {
	if !LegacyRoom("hvteyfkjey") || ValidRoom("hvteyfkjey") {
		t.Fatal("an old code is not a checked one")
	}
	if got := MigrateRoom("hvteyfkjey"); got != "hvteyfkjeyfq" {
		t.Fatalf("MigrateRoom = %q", got)
	}
	if got := MigrateRoom("hvteyfkjeyfq"); got != "hvteyfkjeyfq" {
		t.Fatalf("a checked code moved: %q", got)
	}
	before := LegacyRoomsUntil.Add(-time.Hour)
	if got := EnteredRoom("hvteyfkjey", before); got != "hvteyfkjeyfq" {
		t.Fatalf("typed old code before the end: %q", got)
	}
	if got := EnteredRoom("hvteyfkjey", LegacyRoomsUntil); got != "" {
		t.Fatalf("typed old code after the end: %q", got)
	}
	if got := EnteredRoom("hvteyfkjeyfr", before); got != "" {
		t.Fatalf("a wrong check was taken: %q", got)
	}
	share := Share{ID: "aaaaaaaaaaaaaaaaaaaa"}
	if share.Room() != "aaaaaaaaaaaaaaaaaaaaxa" {
		t.Fatalf("old share link room %q", share.Room())
	}
	if code := NewShareCode(); len(code) != ShareCodeLength+2 || (Share{ID: code}).Room() != code {
		t.Fatalf("new share code %q", code)
	}
}

func TestConfigMovesOldRoom(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"room":"hvteyfkjey"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	config, err := LoadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if config.Room != "hvteyfkjeyfq" {
		t.Fatalf("room %q", config.Room)
	}
	again, err := LoadConfig(dir)
	if err != nil || again.Room != "hvteyfkjeyfq" {
		t.Fatalf("saved room %q, %v", again.Room, err)
	}
}
