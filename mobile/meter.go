package foldersync

import (
	"encoding/json"
	"os"
	"sync"
	"time"

	"streaming-cdn-sync/internal/engine"
)

// defaultMobileDataLimit is a day's mobile data for backing up, until the
// user picks another.
const defaultMobileDataLimit = 500_000_000

// dataMeter counts what this phone sends and receives over mobile data each
// day, against the limit the user set (0: none). The app says which network it
// is on (SetMetered); the bytes are the sync's own (moved).
type dataMeter struct {
	mu      sync.Mutex
	file    string
	saved   meterFile
	metered bool
	// last: the sync's moved bytes at the last look (it counts from 0 at each start).
	last int64
}

type meterFile struct {
	Day   string `json:"day"`
	Used  int64  `json:"used"`
	Limit int64  `json:"limit"`
}

// mobileData is the meter as State reports it.
type mobileData struct {
	Used  int64 `json:"used"`
	Limit int64 `json:"limit"`
	// Over: today's limit is reached; backing up waits for Wi-Fi (or tomorrow).
	Over bool `json:"over"`
}

func openMeter(file string) *dataMeter {
	m := &dataMeter{file: file, saved: meterFile{Limit: defaultMobileDataLimit}}
	if data, err := os.ReadFile(file); err == nil {
		_ = json.Unmarshal(data, &m.saved)
	}
	return m
}

// moved is what the sync sent and received, in file pieces, since it started.
func moved(status engine.Status) int64 { return status.ServedBytes + status.FetchedBytes }

func today() string { return time.Now().Format("2006-01-02") }

// note takes in the sync's moved bytes now: what moved since the last look
// counts if the phone is on mobile data.
func (m *dataMeter) note(served int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sent := served - m.last
	if sent < 0 {
		sent = served
	}
	m.last = served
	m.rollLocked()
	if m.metered && sent > 0 {
		m.saved.Used += sent
		m.saveLocked()
	}
}

// restarted: the sync starts again, counting from 0.
func (m *dataMeter) restarted() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.last = 0
}

func (m *dataMeter) setMetered(metered bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.metered = metered
}

func (m *dataMeter) setLimit(limit int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if limit < 0 {
		limit = 0
	}
	m.saved.Limit = limit
	m.saveLocked()
}

func (m *dataMeter) state() mobileData {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rollLocked()
	return mobileData{Used: m.saved.Used, Limit: m.saved.Limit, Over: m.saved.Limit > 0 && m.saved.Used >= m.saved.Limit}
}

// rollLocked starts a new day's count.
func (m *dataMeter) rollLocked() {
	if day := today(); m.saved.Day != day {
		m.saved.Day, m.saved.Used = day, 0
		m.saveLocked()
	}
}

func (m *dataMeter) saveLocked() {
	if data, err := json.Marshal(m.saved); err == nil {
		_ = os.WriteFile(m.file, data, 0o600)
	}
}
