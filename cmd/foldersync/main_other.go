//go:build linux || darwin

// FolderSync for Mac and Linux: one background program that syncs, keeps
// itself up to date from the website and serves the settings page on a
// local address; opening FolderSync (the app, the launcher entry or the
// command) starts it if it is not running and opens the settings page in
// the browser. It starts again at sign-in (a LaunchAgent on the Mac, an
// autostart entry on Linux).
//
// The folders are full copies (no placeholder files as on Windows).
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"streaming-cdn-sync/internal/app"
	"streaming-cdn-sync/internal/engine"
	"streaming-cdn-sync/internal/lang"
	"streaming-cdn-sync/internal/product"
	"streaming-cdn-sync/internal/report"
	"streaming-cdn-sync/internal/update"
)

// version is set at build time (-ldflags "-X main.version=…").
var version = "0.1.0-dev"

const updateEvery = time.Hour

func main() {
	service := flag.Bool("service", false, "run the background program")
	background := flag.Bool("background", false, "start the background program without opening the settings page")
	quit := flag.Bool("quit", false, "end the background program (it starts again at the next sign-in or when FolderSync is opened)")
	uninstall := flag.Bool("uninstall", false, "remove the app (the synced folders stay)")
	portable := flag.Bool("portable", false, "run from here without installing")
	flag.Parse()
	dir := app.DataDir()
	exe, _ := os.Executable()
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	switch {
	case *service:
		runService(dir, exe)
	case *quit:
		app.MarkStopped(dir)
		stopService(dir)
	case *uninstall:
		removeApp(dir, exe)
	default:
		// A plain start: install (Linux: copy into place; both: start at
		// sign-in), start the background program, open the settings page.
		if !*portable && app.Profile() == "" {
			installed, err := install(exe)
			if err != nil {
				tell(lang.T("install_failed", err))
				os.Exit(1)
			}
			exe = installed
		}
		app.ClearStopped(dir)
		remote, err := connect(dir, exe, 30*time.Second)
		if err != nil {
			tell(lang.T("sync_start_failed", err))
			os.Exit(1)
		}
		if !*background {
			if err := openPath(remote.Info().URL); err != nil {
				fmt.Println(lang.T("settings_title", product.Name) + ": " + remote.Info().URL)
			}
		}
	}
}

// ---- the background program ------------------------------------------------------

func runService(dir, exe string) {
	_ = os.MkdirAll(dir, 0o700)
	release, err := lockFile(filepath.Join(dir, "service.lock"))
	if err != nil {
		return // one is running already
	}
	defer release()
	update.Tidy(exe)
	logger := openLog(dir)
	if app.Stopped(dir) {
		logger.Info("not starting: FolderSync was ended")
		return
	}
	logger.Info("the background program starts", "version", version, "pid", os.Getpid(), "system", runtime.GOOS+"/"+runtime.GOARCH)
	runner, err := app.NewRunner(dir, nil, logger)
	if err != nil {
		logger.Error("the settings cannot be read", "err", err)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	restart := make(chan bool, 1)
	finish := func(again bool) {
		select {
		case restart <- again:
		default:
		}
	}
	updater := &update.Updater{
		Origin: func() string { return runner.Config().Origin }, Exe: exe, Current: version,
		ManifestName: updateManifest(exe), Apply: updateApply(exe),
		Installed: func(latest string) {
			afterUpdate(exe)
			logger.Info("a new version is in place; restarting", "version", latest)
			finish(true)
		},
	}
	enabled := !strings.Contains(version, "-dev") && (app.Profile() == "" || os.Getenv("FOLDERSYNC_UPDATE_TEST") != "")
	runner.Version = version
	runner.BackgroundInstalled = func() bool { return startupInstalled() }
	runner.UpdateStatus = func() app.UpdateStatus {
		if !enabled {
			return app.UpdateStatus{State: "off"}
		}
		status := updater.Status()
		out := app.UpdateStatus{Latest: status.Latest, State: status.State, Error: status.Error}
		if !status.Checked.IsZero() {
			out.Checked = status.Checked.UnixMilli()
		}
		return out
	}
	desktop := app.Desktop{
		Open:   func(path string) { _ = openPath(path) },
		Forget: func(engine.FolderConfig) {},
	}
	// Without a picker (a Linux desktop with neither dialog) the settings page asks for the path.
	if hasPicker() {
		desktop.PickFolder, desktop.PickFiles = pickFolder, pickFiles
	}
	settings, err := app.StartSettings(runner, desktop)
	if err != nil {
		logger.Error("the settings actions cannot start", "err", err)
		return
	}
	settings.OnQuit = func() { finish(false) }
	settings.CheckUpdate = func() (warning, err error) {
		if !enabled {
			return nil, lang.Error("update_off")
		}
		installed, err := updater.Check(ctx)
		if err != nil {
			return nil, lang.Error("update_check_failed", err)
		}
		if !installed {
			return lang.Error("update_latest", version), nil
		}
		return lang.Error("update_restarting"), nil
	}
	runner.Start()
	if err := app.PublishService(dir, settings, version); err != nil {
		logger.Error("the background program cannot announce itself", "err", err)
	}
	if enabled {
		go updater.Run(ctx, updateEvery)
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(30 * time.Second):
			}
			data, err := os.ReadFile(filepath.Join(dir, "service.json"))
			if err != nil || !strings.Contains(string(data), fmt.Sprintf(`"pid":%d`, os.Getpid())) {
				_ = app.PublishService(dir, settings, version)
			}
		}
	}()
	again := <-restart
	cancel()
	app.WithdrawService(dir)
	runner.Stop()
	release()
	logger.Info("the background program ends", "restart", again)
	if again {
		// The new version takes this process's place.
		if err := syscall.Exec(exe, []string{exe, "--service"}, os.Environ()); err != nil {
			logger.Error("the new version did not start", "err", err)
		}
	}
}

// connect reaches the background program, starting it if it is not running.
func connect(dir, exe string, wait time.Duration) (*app.Remote, error) {
	if remote, err := app.Connect(dir); err == nil {
		return remote, nil
	}
	if err := startDetached(exe, "--service"); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		time.Sleep(500 * time.Millisecond)
		if remote, err := app.Connect(dir); err == nil {
			return remote, nil
		}
	}
	return nil, lang.Error("service_not_started")
}

func stopService(dir string) {
	remote, err := app.Connect(dir)
	if err != nil {
		return
	}
	remote.Quit()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if process, err := os.FindProcess(remote.Info().PID); err != nil || process.Signal(syscall.Signal(0)) != nil {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// startDetached starts the program in a session of its own (it outlives the
// terminal or the launcher that started it).
func startDetached(exe string, arguments ...string) error {
	command := exec.Command(exe, arguments...)
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := command.Start(); err != nil {
		return err
	}
	return command.Process.Release()
}

// lockFile holds a file locked for this process (one background program per user).
func lockFile(path string) (func(), error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		return nil, err
	}
	released := false
	return func() {
		if !released {
			released = true
			_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
			file.Close()
		}
	}, nil
}

// openLog writes to log.txt in the app data folder, started afresh past 5
// MB; a crash and the errors are reported (package report) unless turned off.
func openLog(dir string) *slog.Logger {
	path := filepath.Join(dir, "log.txt")
	if info, err := os.Stat(path); err == nil && info.Size() > 5<<20 {
		_ = os.Rename(path, path+".1")
	}
	reporter := newReporter(dir, "service", path)
	if reporter != nil {
		reporter.CatchCrashes()
	}
	var out io.Writer = io.Discard
	if file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		out = file
	}
	level := slog.LevelInfo
	if os.Getenv("FOLDERSYNC_DEBUG") != "" {
		level = slog.LevelDebug
	}
	return slog.New(report.Handler(slog.NewTextHandler(out, &slog.HandlerOptions{Level: level}), reporter))
}

// newReporter: as on Windows (not for a build under development or a test profile).
func newReporter(dir, process, logFile string) *report.Reporter {
	if (strings.Contains(version, "-dev") || app.Profile() != "") && os.Getenv("FOLDERSYNC_REPORT_TEST") == "" {
		return nil
	}
	return &report.Reporter{
		Dir: dir, App: "foldersync", Version: version, Process: process, LogFile: logFile,
		Origin: func() string { return app.ReadConfig(dir).Origin },
		Hidden: func() []string { return app.PrivateWords(app.ReadConfig(dir)) },
	}
}

// removeApp ends the background program and removes what install set up.
// The synced folders, and the settings, stay.
func removeApp(dir, exe string) {
	app.MarkStopped(dir)
	stopService(dir)
	if err := uninstall(exe); err != nil {
		tell(lang.T("remove_failed", err))
		os.Exit(1)
	}
	app.ClearStopped(dir)
	tell(lang.T("removed", product.Name))
}
