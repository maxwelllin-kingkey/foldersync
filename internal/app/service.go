package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"streaming-cdn-sync/internal/lang"
)

// The app runs as two programs. The background program ("--service") does
// the syncing; it starts with the computer (a startup task, before anyone
// signs in) and keeps the settings actions behind a local address with a
// secret (StartSettings). The settings window and the notification icon run
// in the signed-in session and use it through that address, found in
// service.json in the app data folder.

// ServiceInfo is how the settings window finds the background program.
type ServiceInfo struct {
	URL     string `json:"url"`
	PID     int    `json:"pid"`
	Version string `json:"version"`
}

func serviceFile(dir string) string { return filepath.Join(dir, "service.json") }

// PublishService writes where the background program can be reached (readable by its user only).
func PublishService(dir string, settings *Settings, version string) error {
	data, _ := json.Marshal(ServiceInfo{URL: settings.URL(), PID: os.Getpid(), Version: version})
	file := serviceFile(dir)
	if err := os.WriteFile(file+".tmp", data, 0o600); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

// WithdrawService removes service.json (the background program is ending).
func WithdrawService(dir string) { _ = os.Remove(serviceFile(dir)) }

// "End FolderSync" in the notification icon stops everything until FolderSync
// is started again: this file in the app data folder keeps the startup
// task's checks from bringing the background program back.
func stoppedFile(dir string) string { return filepath.Join(dir, "stopped") }

// MarkStopped records that the user ended FolderSync.
func MarkStopped(dir string) { _ = os.WriteFile(stoppedFile(dir), []byte("ended from the notification icon\n"), 0o600) }

// ClearStopped undoes MarkStopped (FolderSync is started again).
func ClearStopped(dir string) { _ = os.Remove(stoppedFile(dir)) }

// Stopped reports whether the user ended FolderSync.
func Stopped(dir string) bool {
	_, err := os.Stat(stoppedFile(dir))
	return err == nil
}

// Backend is what the settings window works with: the state now, and the actions.
type Backend interface {
	State() State
	Do(action string, request Request) (warning, err error)
}

// State is the runner's state (Settings as a Backend, in one program).
func (s *Settings) State() State { return s.runner.State() }

// Remote is the background program, seen from the settings window: its
// state, fetched every second, and its actions.
type Remote struct {
	info   ServiceInfo
	client *http.Client

	mu      sync.Mutex
	state   State
	alive   bool
	changed time.Time
}

// Connect reaches the background program for the app data folder dir.
func Connect(dir string) (*Remote, error) {
	data, err := os.ReadFile(serviceFile(dir))
	if err != nil {
		return nil, err
	}
	var info ServiceInfo
	if err := json.Unmarshal(data, &info); err != nil || !strings.HasPrefix(info.URL, "http://127.0.0.1:") {
		return nil, errors.New("unreadable service.json")
	}
	remote := &Remote{info: info, client: &http.Client{Timeout: 5 * time.Second}}
	if err := remote.refresh(); err != nil {
		return nil, err
	}
	return remote, nil
}

// Info is how this background program was found (its version, its process).
func (r *Remote) Info() ServiceInfo { return r.info }

func (r *Remote) refresh() error {
	response, err := r.client.Get(r.info.URL + "api/state")
	if err != nil {
		r.setAlive(false)
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		r.setAlive(false)
		return fmt.Errorf("the background program answered %d", response.StatusCode)
	}
	var body struct {
		State State `json:"state"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		return err
	}
	r.mu.Lock()
	r.state, r.alive, r.changed = body.State, true, time.Now()
	r.mu.Unlock()
	return nil
}

func (r *Remote) setAlive(alive bool) {
	r.mu.Lock()
	r.alive = alive
	r.mu.Unlock()
}

// Follow fetches the state every second until ctx ends.
func (r *Remote) Follow(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = r.refresh()
		}
	}
}

// Alive: the background program answered lately.
func (r *Remote) Alive() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.alive
}

// State is the background program's state as last fetched.
func (r *Remote) State() State {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state
}

// Do carries out an action in the background program.
func (r *Remote) Do(action string, request Request) (warning, err error) {
	data, _ := json.Marshal(request)
	// Checking storage takes up to half a minute.
	client := &http.Client{Timeout: 90 * time.Second}
	post, err := http.NewRequest(http.MethodPost, r.info.URL+action, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	post.Header.Set("Content-Type", "application/json")
	post.Header.Set("Accept-Language", lang.Current().Name) // its messages in this window's language
	response, err := client.Do(post)
	if err != nil {
		return nil, lang.Error("service_silent", err)
	}
	defer response.Body.Close()
	var body struct {
		Error   string `json:"error"`
		Warning string `json:"warning"`
		State   *State `json:"state"`
	}
	_ = json.NewDecoder(response.Body).Decode(&body)
	if response.StatusCode != http.StatusOK {
		if body.Error == "" {
			body.Error = lang.T("service_answered", response.StatusCode)
		}
		return nil, errors.New(body.Error)
	}
	if body.State != nil {
		r.mu.Lock()
		r.state = *body.State
		r.mu.Unlock()
	}
	if body.Warning != "" {
		warning = errors.New(body.Warning)
	}
	return warning, nil
}

// Quit asks the background program to end.
func (r *Remote) Quit() {
	response, err := r.client.Post(r.info.URL+"api/quit", "application/json", nil)
	if err == nil {
		response.Body.Close()
	}
}
