package engine

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// DefaultRelayBytesPerDay: what one device may move through the relay in a
// day, both ways, every room together. Direct connections are not counted:
// they cost nobody anything. The relay is paid for by the service, so it has
// an allowance; the day turns at midnight UTC.
const DefaultRelayBytesPerDay = 2 << 30

var errRelayAllowance = errors.New("today's relay allowance is used up")

// RelayMeter counts relayed content bytes for a day. One meter is shared by
// every engine of a device (its room and its share links); it is kept in a
// file so a restart does not start the day over.
type RelayMeter struct {
	mu    sync.Mutex
	file  string
	limit int64
	Day   string `json:"day"`
	Used  int64  `json:"used"`
	saved time.Time
}

// NewRelayMeter loads the meter kept at file ("": not kept). limit 0: the default.
func NewRelayMeter(file string, limit int64) *RelayMeter {
	if limit <= 0 {
		limit = DefaultRelayBytesPerDay
	}
	meter := &RelayMeter{file: file, limit: limit}
	if file != "" {
		if data, err := os.ReadFile(file); err == nil {
			_ = json.Unmarshal(data, meter)
		}
	}
	return meter
}

func (m *RelayMeter) rollLocked() {
	if day := time.Now().UTC().Format("2006-01-02"); m.Day != day {
		m.Day, m.Used = day, 0
	}
}

// Left is what may still go through the relay today.
func (m *RelayMeter) Left() int64 {
	if m == nil {
		return 1 << 62
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rollLocked()
	return m.limit - m.Used
}

// Add counts bytes that went through the relay.
func (m *RelayMeter) Add(bytes int) {
	if m == nil || bytes <= 0 {
		return
	}
	m.mu.Lock()
	m.rollLocked()
	m.Used += int64(bytes)
	save := m.file != "" && time.Since(m.saved) > 10*time.Second
	var data []byte
	if save {
		m.saved = time.Now()
		data, _ = json.Marshal(m)
	}
	m.mu.Unlock()
	if save {
		_ = os.MkdirAll(filepath.Dir(m.file), 0o700)
		if os.WriteFile(m.file+".tmp", data, 0o600) == nil {
			_ = os.Rename(m.file+".tmp", m.file)
		}
	}
}

// Usage is what the app shows: used and allowed today.
func (m *RelayMeter) Usage() (used, limit int64) {
	if m == nil {
		return 0, 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rollLocked()
	return m.Used, m.limit
}
