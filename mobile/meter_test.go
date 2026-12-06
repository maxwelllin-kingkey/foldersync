package foldersync

import (
	"path/filepath"
	"testing"
)

// Only what is sent on mobile data counts, per day, against the limit; the
// count survives the app ending, and the sync's restarts (counting from 0).
func TestMobileDataMeter(t *testing.T) {
	file := filepath.Join(t.TempDir(), "mobile-data.json")
	m := openMeter(file)
	if got := m.state(); got.Limit != defaultMobileDataLimit || got.Used != 0 || got.Over {
		t.Fatalf("new: %+v", got)
	}
	m.note(1000) // Wi-Fi
	m.setMetered(true)
	m.note(1500)
	m.restarted()
	m.note(200)
	if got := m.state().Used; got != 700 {
		t.Fatalf("used %d, want 700", got)
	}
	m.setLimit(600)
	if !m.state().Over {
		t.Fatal("over the limit, not said")
	}
	again := openMeter(file)
	if got := again.state(); got.Used != 700 || got.Limit != 600 || !got.Over {
		t.Fatalf("after a restart: %+v", got)
	}
	again.saved.Day = "2000-01-01" // yesterday's
	if got := again.state(); got.Used != 0 || got.Over {
		t.Fatalf("a new day: %+v", got)
	}
	again.setLimit(0)
	again.setMetered(true)
	again.note(1 << 40)
	if again.state().Over {
		t.Fatal("over with no limit")
	}
}
