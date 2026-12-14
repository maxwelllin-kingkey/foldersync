// Package foldersync is FolderSync for the phone apps (Android, iOS), bound
// with gomobile (Java class foldersync.Foldersync, Swift FoldersyncStart and
// so on). A phone backs up its photos to the computers of its room: each
// photo folder is a send-only folder (engine.AccessSend), and the phone takes
// in none of the computers' folders as a whole (app.Config.SendOnly): it
// keeps only the files and folders of them it chooses (files.go), synced
// both ways.
//
// The app calls Start when it may sync (in the foreground, or a background
// run the system allowed, on a network the user allows), polls State, and
// calls Stop when it has to end. Everything is kept in the folder given to
// Start: the settings, the indexes, which photos the computers already have,
// the log.
package foldersync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"streaming-cdn-sync/internal/app"
	"streaming-cdn-sync/internal/engine"
	"streaming-cdn-sync/internal/report"
	"streaming-cdn-sync/internal/update"
)

var (
	mu       sync.Mutex
	dir      string
	version  string
	runner   *app.Runner
	backup   *backupShell
	meter    *dataMeter
	native   *report.Reporter
	logFile  *os.File
	appLog   *slog.Logger
	running  bool
	openedAt time.Time
)

// Open opens the app's data in dataDir (made the first time, with the
// phone's name as its device name) without syncing yet, and sends what an
// earlier run's crash left. Call it as the app starts; again, it does nothing.
func Open(dataDir, deviceName, appVersion string) error {
	mu.Lock()
	defer mu.Unlock()
	if runner != nil {
		return nil
	}
	return open(dataDir, deviceName, appVersion)
}

// Start syncs (if a room is set): the app is in front, or a background run
// the system allowed, on a network the user allows. Open comes first.
func Start() error {
	mu.Lock()
	defer mu.Unlock()
	if runner == nil {
		return errors.New("FolderSync has not been opened")
	}
	if !running {
		forgetMissing(runner, dir)
		meter.restarted()
		runner.Start()
		running, openedAt = true, time.Now()
		go pruneCache()
	}
	return nil
}

func open(dataDir, deviceName, appVersion string) error {
	if dataDir == "" {
		return errors.New("no data folder")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	// Go's own temporary files (none expected) stay in the app's folder:
	// a phone has no writable system one.
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		temporary := filepath.Join(dataDir, "tmp")
		_ = os.MkdirAll(temporary, 0o700)
		_ = os.Setenv("TMPDIR", temporary)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "config.json")); errors.Is(err, os.ErrNotExist) {
		name := strings.TrimSpace(deviceName)
		if name == "" {
			name = "Phone"
		}
		if err := (&app.Config{DeviceName: name, SendOnly: true}).Save(dataDir); err != nil {
			return err
		}
	}
	dir, version = dataDir, appVersion
	logger := openLog()
	appLog = logger
	backup = openBackup(filepath.Join(dataDir, "backed-up.json"))
	meter = openMeter(filepath.Join(dataDir, "mobile-data.json"))
	r, err := app.NewRunner(dataDir, backup, logger)
	if err != nil {
		return err
	}
	r.Version = appVersion
	if !r.Config().SendOnly {
		if err := r.Change(func(c *app.Config) error { c.SendOnly = true; return nil }); err != nil {
			return err
		}
		r.Stop()
	}
	runner = r
	native = newReporter("native")
	if native != nil {
		native.SendSavedCrash()
	}
	logger.Info("the app starts", "version", appVersion)
	return nil
}

func openLog() *slog.Logger {
	path := filepath.Join(dir, "log.txt")
	if info, err := os.Stat(path); err == nil && info.Size() > 2<<20 {
		_ = os.Rename(path, path+".1")
	}
	reporter := newReporter("sync")
	if reporter != nil {
		reporter.CatchCrashes()
	}
	var out io.Writer = io.Discard
	if file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		out, logFile = file, file
	}
	return slog.New(report.Handler(slog.NewTextHandler(out, &slog.HandlerOptions{Level: slog.LevelInfo}), reporter))
}

// newReporter: errors and crashes go to the website, as on the computers
// (not from a build under development).
func newReporter(process string) *report.Reporter {
	if strings.Contains(version, "-dev") && os.Getenv("FOLDERSYNC_REPORT_TEST") == "" {
		return nil
	}
	return &report.Reporter{
		Dir: dir, App: "foldersync", Version: version, Process: process, LogFile: filepath.Join(dir, "log.txt"),
		Origin: func() string { return app.ReadConfig(dir).Origin },
		Hidden: func() []string { return app.PrivateWords(app.ReadConfig(dir)) },
	}
}

// Stop ends syncing (the app goes to the background without a run allowed,
// or the network is one the user does not allow) and saves what it knows.
func Stop() {
	mu.Lock()
	defer mu.Unlock()
	if runner != nil && running {
		meter.note(moved(runner.State().Sync))
		runner.Stop()
		running = false
	}
	if backup != nil {
		backup.save()
	}
}

func current() (*app.Runner, error) {
	mu.Lock()
	defer mu.Unlock()
	if runner == nil {
		return nil, errors.New("FolderSync has not started")
	}
	return runner, nil
}

// Join joins the room of a code, or of a room's link
// (https://.../foldersync/<code>). The phone's photo folders go with it.
func Join(entered string) error {
	r, err := current()
	if err != nil {
		return err
	}
	code := roomFromEntered(entered)
	if !app.ValidRoom(code) {
		if strings.Contains(entered, "/foldersync/s/") {
			return errors.New(text("go_share_link"))
		}
		return errors.New(text("go_room_invalid"))
	}
	return r.Change(func(c *app.Config) error {
		// The photos and the inbox are this phone's, not a room's: they follow it.
		switchRoom(c, code)
		return nil
	})
}

// RoomOf is the room code in what someone typed, pasted or scanned (a code,
// a room link, or the link of a room's QR code), "" when there is none: what
// the app asks about before it leaves one room for another.
func RoomOf(entered string) string {
	code := roomFromEntered(entered)
	if !app.ValidRoom(code) {
		return ""
	}
	return code
}

// roomFromEntered is the code in what someone typed or pasted: a code (spaces
// and dashes left out), a room link (https://.../foldersync/<code>) or the
// link of a room's QR code (https://.../foldersync/app/<code>), which opens
// this app on a phone that has it.
func roomFromEntered(entered string) string {
	text := strings.TrimSpace(entered)
	if parsed, err := url.Parse(text); err == nil && parsed.Host != "" {
		parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
		switch {
		case len(parts) == 2 && parts[0] == "foldersync":
			text = parts[1]
		case len(parts) == 3 && parts[0] == "foldersync" && parts[1] == "app":
			text = parts[2]
		default:
			return ""
		}
	}
	code := strings.ToLower(strings.NewReplacer(" ", "", "-", "").Replace(text))
	return app.EnteredRoom(code, time.Now())
}

// SetServer points the app at another website (tests, a server of one's
// own): https, or http on this machine.
func SetServer(origin string) error {
	r, err := current()
	if err != nil {
		return err
	}
	parsed, err := url.Parse(strings.TrimRight(strings.TrimSpace(origin), "/"))
	if err != nil || parsed.Host == "" || parsed.Path != "" ||
		!(parsed.Scheme == "https" || parsed.Scheme == "http" && (parsed.Hostname() == "127.0.0.1" || parsed.Hostname() == "localhost")) {
		return errors.New("not a website address")
	}
	if r.Config().Origin == parsed.String() {
		return nil
	}
	return r.Change(func(c *app.Config) error { c.Origin = parsed.String(); return nil })
}

// NewerVersion asks the website for the version on its download list
// manifestName (the Android app from the website:
// "foldersync-manifest-android.json") and returns it when it is later than
// this app's; "" when it is not, or the website cannot be reached. It waits
// for the network (10 seconds at most): never on the main thread.
func NewerVersion(manifestName string) string {
	r, err := current()
	if err != nil {
		return ""
	}
	origin := r.Config().Origin
	if origin == "" {
		origin = app.DefaultOrigin
	}
	checker := &update.Updater{Origin: func() string { return origin }, ManifestName: manifestName}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	latest, err := checker.Latest(ctx)
	mu.Lock()
	running := version
	mu.Unlock()
	if err != nil || !update.Newer(latest.Version, running) {
		return ""
	}
	return latest.Version
}

// Leave leaves the room (the photos stay on the phone and on the computers).
func Leave() error {
	r, err := current()
	if err != nil {
		return err
	}
	return r.Change(func(c *app.Config) error {
		switchRoom(c, "")
		return nil
	})
}

// SetDeviceName names this phone for the computers (1-32 characters).
func SetDeviceName(name string) error {
	r, err := current()
	if err != nil {
		return err
	}
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 32 {
		return errors.New(text("go_device_name"))
	}
	if r.Config().DeviceName == name {
		return nil
	}
	return r.Change(func(c *app.Config) error { c.DeviceName = name; return nil })
}

// PhotoFolder is one folder of photos this phone backs up.
type photoFolder struct {
	Name string `json:"name"`
	Path string `json:"path"`
	// Key, if given, names the folder for good instead of its path (iOS:
	// an app's folders move when it is updated): the computers keep
	// seeing the same folder.
	Key string `json:"key,omitempty"`
}

// SetPhotoFolders sets the folders this phone backs up, as JSON:
// [{"name":"Pixel 8 camera","path":"/storage/emulated/0/DCIM"}]; "[]" for none.
// Each arrives on the computers as a folder of that name. A "key" keeps a
// folder the same one when its path changes.
func SetPhotoFolders(foldersJSON string) error {
	r, err := current()
	if err != nil {
		return err
	}
	var wanted []photoFolder
	if err := json.Unmarshal([]byte(foldersJSON), &wanted); err != nil {
		return err
	}
	config := r.Config()
	var next []engine.FolderConfig
	for _, folder := range wanted {
		name := strings.TrimSpace(folder.Name)
		if name == "" || folder.Path == "" || len([]rune(name)) > 80 {
			return errors.New("a photo folder needs a name and a path")
		}
		key := folder.Path
		if folder.Key != "" {
			key = "key:" + folder.Key
		}
		sum := sha256.Sum256([]byte(config.DeviceID + "\x00" + key))
		next = append(next, engine.FolderConfig{ID: "ph" + hex.EncodeToString(sum[:])[:14], Name: name, Path: filepath.Clean(folder.Path), Access: engine.AccessSend})
	}
	before := sendFolders(config.Folders)
	if sameFolders(before, next) {
		return nil
	}
	// Photo folders only added (photo access given, backing up turned on)
	// while syncing: added to the running sync, which stopping and starting
	// again would hold up for a while.
	if sync := r.Sync(); sync != nil && len(before) == 0 {
		if err := r.ChangeLive(func(c *app.Config) error {
			c.Folders = append(withoutSendFolders(c.Folders), next...)
			return nil
		}); err != nil {
			return err
		}
		for _, folder := range next {
			if _, err := sync.UpsertFolder(folder); err != nil {
				return err
			}
		}
		return nil
	}
	return r.Change(func(c *app.Config) error {
		c.Folders = append(withoutSendFolders(c.Folders), next...)
		return nil
	})
}

func sendFolders(folders []engine.FolderConfig) []engine.FolderConfig {
	var out []engine.FolderConfig
	for _, folder := range folders {
		if folder.Access == engine.AccessSend {
			out = append(out, folder)
		}
	}
	return out
}

func withoutSendFolders(folders []engine.FolderConfig) []engine.FolderConfig {
	var out []engine.FolderConfig
	for _, folder := range folders {
		if folder.Access != engine.AccessSend {
			out = append(out, folder)
		}
	}
	return out
}

func sameFolders(a, b []engine.FolderConfig) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Name != b[i].Name || a[i].Path != b[i].Path {
			return false
		}
	}
	return true
}

// State is the app's state as JSON (see phoneState).
func State() string {
	mu.Lock()
	r, isRunning, since := runner, running, openedAt
	mu.Unlock()
	if r == nil {
		return `{"started":false}`
	}
	state := r.State()
	out := phoneState{
		Started: true, Running: isRunning && state.Running, Error: state.Error, Room: state.Room, Web: state.Web,
		Device: state.Device, Version: version, ErrorReports: state.ErrorReports,
		RelayUsed: state.RelayUsed, RelayLimit: state.RelayLimit, RelayQuota: state.RelayQuota,
		Network: state.Network, Connected: []string{},
	}
	if isRunning {
		out.RunningFor = int64(time.Since(since).Seconds())
	}
	for _, device := range state.Sync.Devices {
		out.Connected = append(out.Connected, device.Name)
	}
	for _, folder := range sendFolders(r.Config().Folders) {
		out.Photos.Folders = append(out.Photos.Folders, photoFolder{Name: folder.Name, Path: folder.Path})
	}
	folders := sendFolders(r.Config().Folders)
	out.Photos.Progress = backup.progress(folders)
	if isRunning {
		adoptNew(r)
		sweep(r)
	}
	out.Files = keptFolders(r.Config(), state.Sync)
	out.Served = state.Sync.Served
	if isRunning {
		meter.note(moved(state.Sync))
	}
	out.MobileData = meter.state()
	if isRunning && backup.shouldRecheck(out.Photos.Progress, len(out.Connected) > 0, out.Served) {
		ids := make([]string, 0, len(folders))
		for _, folder := range folders {
			ids = append(ids, folder.ID)
		}
		r.Recheck(ids...)
	}
	data, _ := json.Marshal(out)
	return string(data)
}

type phoneState struct {
	Started bool `json:"started"`
	// Running: syncing now (a room is set and Start was called).
	Running    bool   `json:"running"`
	RunningFor int64  `json:"runningFor,omitempty"`
	Error      string `json:"error,omitempty"`
	Room       string `json:"room"`
	// Web: the room's web page, to browse and download its files.
	Web          string           `json:"web,omitempty"`
	Device       string           `json:"device"`
	Version      string           `json:"version"`
	ErrorReports bool             `json:"errorReports"`
	Connected    []string         `json:"connected"`
	RelayUsed    int64            `json:"relayUsed"`
	RelayLimit   int64            `json:"relayLimit"`
	RelayQuota   bool             `json:"relayQuota,omitempty"`
	Network      app.NetworkState `json:"network"`
	// Files: the room folders this phone keeps files of (synced both ways).
	Files []keptFolder `json:"files"`
	// Served counts the photo pieces sent while running: whether a run moves on.
	Served     int64      `json:"served"`
	MobileData mobileData `json:"mobileData"`
	Photos     struct {
		Folders  []photoFolder `json:"folders"`
		Progress progress      `json:"progress"`
	} `json:"photos"`
}

// SetMetered says whether the phone is on mobile data now (what is sent
// or received then counts against the day's limit). Call it when the network changes.
func SetMetered(metered bool) {
	mu.Lock()
	m := meter
	mu.Unlock()
	if m != nil {
		m.setMetered(metered)
	}
}

// SetMobileDataLimit sets how many bytes a day syncing may move over
// mobile data (0: no limit).
func SetMobileDataLimit(limit int64) {
	mu.Lock()
	m := meter
	mu.Unlock()
	if m != nil {
		m.setLimit(limit)
	}
}

// SetErrorReports turns the automatic error reports on or off.
func SetErrorReports(on bool) error {
	mu.Lock()
	defer mu.Unlock()
	if dir == "" {
		return errors.New("FolderSync has not started")
	}
	return report.SetOff(dir, !on)
}

// Note writes a line of the app's own (Kotlin or Swift) to the log, as the
// sync's own are (what the app did, for an error report).
func Note(message string) {
	mu.Lock()
	logger := appLog
	mu.Unlock()
	if logger != nil {
		logger.Info("app: " + message)
	}
}

// SaveNativeCrash keeps a crash of the app's own (Kotlin or Swift) code; it
// is sent at the next start. Call it from the uncaught-exception handler.
func SaveNativeCrash(text string) {
	mu.Lock()
	reporter := native
	mu.Unlock()
	if reporter != nil && !report.Off(reporter.Dir) {
		reporter.SaveCrash(text)
	}
}

// SetPhotosComplete says whether the photo folders show every photo the phone
// has (Android with access to all photos and videos): then a backed-up photo
// no longer there was deleted, and is forgotten. Off (as it starts) with
// access to some photos only, and on iOS, where photos are copied out only
// to be sent.
func SetPhotosComplete(complete bool) {
	mu.Lock()
	b := backup
	mu.Unlock()
	if b != nil {
		b.setComplete(complete)
	}
}

// Delivered lists (JSON) the photo files another device has received in full
// since the last call: a copy made only to be sent (iOS) can then go.
func Delivered() string {
	mu.Lock()
	b := backup
	mu.Unlock()
	if b == nil {
		return "[]"
	}
	data, _ := json.Marshal(b.takeDelivered())
	return string(data)
}

// closeAll stops syncing and forgets the open data (tests: the folder can then go).
func closeAll() {
	Stop()
	mu.Lock()
	defer mu.Unlock()
	if logFile != nil {
		_ = logFile.Close()
	}
	runner, backup, meter, native, logFile, appLog, dir = nil, nil, nil, nil, nil, nil, ""
	// The runtime holds the crash file open (Windows will not remove it).
	_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
}
