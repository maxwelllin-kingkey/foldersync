package app

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"streaming-cdn-sync/internal/bucket"
	"streaming-cdn-sync/internal/engine"
	"streaming-cdn-sync/internal/report"
	"streaming-cdn-sync/internal/room"
)

// Runner keeps the sync engine running for the current settings, and
// starts it again when they change.
type Runner struct {
	dir    string
	shell  engine.Shell
	logger *slog.Logger

	mu     sync.Mutex
	config *Config
	engine *engine.Engine
	cancel context.CancelFunc
	done   chan struct{}
	err    string
	// shares: the share links running now, by code.
	shares map[string]*shareRun
	relay  *engine.RelayMeter
	cloud  *bucket.Client
	// network: what the network allows (network.go).
	network      NetworkState
	networkAgain bool
	member       *room.Room
	networkFull  bool
	networkAsk   chan struct{}
	stopNetwork  context.CancelFunc
	// moving: the received folders moving to a new place (move.go).
	moving *MoveState

	// Version, UpdateStatus and BackgroundInstalled fill the state's fields (set before Start).
	Version             string
	UpdateStatus        func() UpdateStatus
	BackgroundInstalled func() bool
	started             bool
}

// NewRunner loads the settings in dir.
func NewRunner(dir string, shell engine.Shell, logger *slog.Logger) (*Runner, error) {
	config, err := LoadConfig(dir)
	if err != nil {
		return nil, err
	}
	runner := &Runner{dir: dir, shell: shell, logger: logger, config: config, shares: map[string]*shareRun{},
		relay: engine.NewRelayMeter(filepath.Join(dir, "relay.json"), 0), networkAsk: make(chan struct{}, 1)}
	go runner.watchExpiry()
	return runner, nil
}

// Config is a copy of the current settings.
// Dir is the app's data folder (settings, indexes).
func (r *Runner) Dir() string { return r.dir }

func (r *Runner) Config() Config {
	r.mu.Lock()
	defer r.mu.Unlock()
	return *r.config.clone()
}

// Start runs the engine if a room is set.
func (r *Runner) Start() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.started {
		// Started again after Stop (a phone app's background runs): the
		// earlier watch ended with Stop.
		ctx, cancel := context.WithCancel(context.Background())
		r.stopNetwork = cancel
		go r.watchNetwork(ctx)
	}
	r.started = true
	r.startLocked()
}

// startLocked runs the room's sync (if a room is set), then the share links;
// not before Start (a phone app changes its settings while it may not sync).
func (r *Runner) startLocked() {
	if !r.started {
		return
	}
	r.migrateSecretLocked()
	r.cloud = nil
	if config, ok := r.config.Storage.bucketConfig(); ok {
		if client, err := bucket.New(config); err == nil {
			r.cloud = client
		}
	}
	r.startRoomLocked()
	r.reconcileSharesLocked()
}

func (r *Runner) startRoomLocked() {
	config := r.config.clone()
	r.err = ""
	if !ValidRoom(config.Room) {
		return
	}
	acceptRoot := config.AcceptRoot
	if config.SendOnly {
		acceptRoot = ""
	}
	// File Explorer shows the folders kept there as one entry.
	if shell, ok := r.shell.(receivedShell); ok {
		shell.SetReceived(acceptRoot)
	}
	sync, err := engine.New(engine.Config{
		DeviceID: config.DeviceID, DeviceName: config.DeviceName,
		StateDir: filepath.Join(r.dir, "state"), Folders: config.Folders, AcceptRoot: acceptRoot,
		Shell: r.shell, Relay: r.relay, Logger: r.logger,
		Cloud: r.cloud, CloudUpload: true, CloudOffer: config.Storage.cloudOffer(), OnCloudOffer: r.adoptOffer,
		OnFoldersChanged: func(folders []engine.FolderConfig) {
			r.mu.Lock()
			r.config.Folders = folders
			_ = r.config.Save(r.dir)
			r.mu.Unlock()
		},
	})
	if err != nil {
		r.err = err.Error()
		r.logger.Error("the sync engine could not start", "err", err)
		return
	}
	member := room.New(room.Config{Origin: config.Origin, Room: config.Room, Name: config.DeviceName, Key: config.Key, Caps: engine.Caps(),
		ForceRelay: os.Getenv("FOLDERSYNC_FORCE_RELAY") != ""}, sync, r.logger)
	sync.Attach(member)
	r.member = member
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	r.engine, r.cancel, r.done = sync, cancel, done
	go func() {
		defer close(done)
		_ = sync.Run(ctx)
	}()
}

func (r *Runner) stopLocked() {
	if r.cancel == nil {
		return
	}
	r.cancel()
	select {
	case <-r.done:
	case <-time.After(5 * time.Second):
	}
	r.engine, r.cancel, r.done = nil, nil, nil
}

// Stop ends syncing (the app is closing).
func (r *Runner) Stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.started = false
	if r.stopNetwork != nil {
		r.stopNetwork()
		r.stopNetwork = nil
	}
	r.stopLocked()
	r.stopSharesLocked()
}

// Change edits the settings, saves them and restarts the engine.
func (r *Runner) Change(edit func(*Config) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.moving != nil && r.moving.Active {
		return errMoving
	}
	next := r.config.clone()
	if err := edit(next); err != nil {
		return err
	}
	if err := next.Save(r.dir); err != nil {
		return err
	}
	r.stopLocked()
	r.config = next
	r.startLocked()
	return nil
}

// migrateSecretLocked moves a storage secret kept for the Windows account
// (as before 0.5) to the computer's scope, which the background program can
// read before anyone signs in. It works while the user is signed in.
func (r *Runner) migrateSecretLocked() {
	storage := r.config.Storage
	if storage == nil || storage.SecretMachine || storage.SecretProtected == "" {
		return
	}
	secret, err := Unprotect(storage.SecretProtected)
	if err != nil {
		return
	}
	protected, err := ProtectForMachine(secret)
	if err != nil {
		return
	}
	next := *storage
	next.SecretProtected, next.SecretMachine = protected, true
	r.config.Storage = &next
	_ = r.config.Save(r.dir)
}

// UpdateStatus is what the last check for a new version found.
type UpdateStatus struct {
	Checked int64  `json:"checked,omitempty"` // Unix ms
	Latest  string `json:"latest,omitempty"`
	// State: "current", "downloading", "ready" (installed, restarting), "failed", "off".
	State string `json:"state,omitempty"`
	Error string `json:"error,omitempty"`
}

// adoptOffer takes the storage settings another computer of the room passed
// on, if they are newer and this computer takes part in sharing them.
func (r *Runner) adoptOffer(data []byte) {
	offered, err := storageFromOffer(data)
	if err != nil {
		return
	}
	r.mu.Lock()
	current := r.config.Storage
	r.mu.Unlock()
	if current != nil && (!current.Share || current.Updated >= offered.Updated) {
		return
	}
	go func() {
		_ = r.Change(func(c *Config) error {
			if c.Storage != nil && c.Storage.Updated >= offered.Updated {
				return nil
			}
			c.Storage = offered
			return nil
		})
	}()
}

// State is what the tray and the settings page show.
type State struct {
	Running bool   `json:"running"`
	Error   string `json:"error,omitempty"`
	Room    string `json:"room"`
	Web     string `json:"web,omitempty"`
	// Phone is the link of the room's QR code (PhoneLink).
	Phone   string       `json:"phone,omitempty"`
	Shares  []ShareState `json:"shares"`
	Storage StorageView  `json:"storage"`
	// AcceptRoot is where folders other computers share are kept; Moving, the
	// move of the received ones to a new place (running, or how it ended).
	AcceptRoot string     `json:"acceptRoot"`
	Moving     *MoveState `json:"moving,omitempty"`
	// Version is this program's; Update what the last check for a newer one found.
	Version string       `json:"version"`
	Update  UpdateStatus `json:"update"`
	// Background: the startup task is installed (it runs before anyone signs in).
	Background bool `json:"background"`
	// ErrorReports: what goes wrong is sent to the website (turned off by a marker; see package report).
	ErrorReports bool `json:"errorReports"`
	// RelayUsed / RelayLimit: today's relayed bytes on this device, and its allowance.
	RelayUsed  int64 `json:"relayUsed"`
	RelayLimit int64 `json:"relayLimit"`
	// RelayQuota: the relay was refused today because this network's daily
	// allowance of relay credentials is used up (not a connection failure).
	RelayQuota bool `json:"relayQuota,omitempty"`
	// Network: whether this network allows direct connections (netcheck).
	Network NetworkState          `json:"network"`
	Device  string                `json:"device"`
	Sync    engine.Status         `json:"sync"`
	Folders []engine.FolderConfig `json:"folders"`
}

// Recheck asks the other devices again for their whole index of these folders (engine.Recheck).
func (r *Runner) Recheck(folderIDs ...string) {
	r.mu.Lock()
	sync := r.engine
	r.mu.Unlock()
	if sync == nil {
		return
	}
	for _, id := range folderIDs {
		sync.Recheck(id)
	}
}

// State reports the app's state now.
func (r *Runner) State() State {
	r.mu.Lock()
	sync, config, errText := r.engine, r.config.clone(), r.err
	folders := config.Folders
	if sync != nil {
		folders = sync.Folders()
	}
	shares := r.sharesStateLocked(config, folders)
	network := r.network
	member := r.member
	var moving *MoveState
	if r.moving != nil {
		copied := *r.moving
		moving = &copied
	}
	r.mu.Unlock()
	state := State{Running: sync != nil, Error: errText, Room: config.Room, Device: config.DeviceName, Folders: config.Folders, Shares: shares}
	state.RelayUsed, state.RelayLimit = r.relay.Usage()
	state.Network = network
	state.Moving = moving
	state.RelayQuota = member != nil && member.RelayQuotaUsed()
	state.Storage = config.Storage.view()
	state.AcceptRoot = config.AcceptRoot
	state.ErrorReports = !report.Off(r.dir)
	state.Version = r.Version
	if r.UpdateStatus != nil {
		state.Update = r.UpdateStatus()
	}
	if r.BackgroundInstalled != nil {
		state.Background = r.BackgroundInstalled()
	}
	if config.Room != "" {
		// The web page for devices the app does not run on.
		state.Web = strings.TrimRight(config.Origin, "/") + "/foldersync/" + config.Room
		state.Phone = PhoneLink(config.Origin, config.Room)
	}
	if sync != nil {
		state.Sync = sync.Status()
		state.Folders = sync.Folders()
	}
	return state
}
