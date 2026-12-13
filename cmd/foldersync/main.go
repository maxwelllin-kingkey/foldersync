//go:build windows

// FolderSync: serverless folder sync for Windows, one executable.
//
// Run the downloaded file and it installs itself for the current user and
// asks once for an administrator's approval to start with the computer.
// The program then runs as two processes:
//
//   - the background program (--service): syncs and shares, from boot (a
//     startup task, before anyone signs in), keeps itself up to date from
//     the website, and serves the settings actions on a local address;
//   - the notification icon and settings window (the signed-in session),
//     which use it, and start it if it is not running.
//
// --uninstall removes it (the synced folders stay); --background starts
// the icon without opening the settings window.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"streaming-cdn-sync/internal/app"
	"streaming-cdn-sync/internal/engine"
	"streaming-cdn-sync/internal/explorer"
	"streaming-cdn-sync/internal/netcheck"
	"streaming-cdn-sync/internal/product"
	"streaming-cdn-sync/internal/report"
	"streaming-cdn-sync/internal/ui"
	"streaming-cdn-sync/internal/update"
	"streaming-cdn-sync/internal/win"
)

// version is set at build time (-ldflags "-X main.version=…").
var version = "0.1.0-dev"

// updateEvery: how often the background program looks for a new version (a small file).
const updateEvery = time.Hour

func main() {
	uninstall := flag.Bool("uninstall", false, "remove the app (synced folders stay)")
	background := flag.Bool("background", false, "start without opening the settings window")
	portable := flag.Bool("portable", false, "run from here without installing")
	service := flag.Bool("service", false, "run the background program")
	installService := flag.Bool("install-service", false, "make the startup task (as administrator)")
	removeService := flag.Bool("remove-service", false, "remove the startup task (as administrator)")
	user := flag.String("user", "", "the user the startup task runs as (a SID)")
	task := flag.String("task", "", "the startup task's name (an elevated copy does not see the test profile)")
	after := flag.Int("after", 0, "wait for this process to end first (a restart after an update)")
	finishRemove := flag.String("finish-remove", "", "remove the installed folder (the uninstaller's copy)")
	started := flag.Bool("started", false, "started by the installer")
	stopAll := flag.Bool("stop-all", false, "end every running copy (the Windows Installer package, before it changes files)")
	msiUninstall := flag.Bool("msi-uninstall", false, "undo what the app set up (the Windows Installer package, before it removes files)")
	flag.Parse()
	install := win.Install{Name: product.Name, Publisher: product.Name, Version: version}
	if *after > 0 {
		win.WaitForExit(*after, 30*time.Second)
	}

	switch {
	case *finishRemove != "":
		_ = install.FinishRemove(*finishRemove)
	case *installService:
		exe := install.Exe()
		if *portable {
			exe, _ = os.Executable()
		}
		name := *task
		if name == "" || !strings.HasPrefix(name, product.Name) {
			name = taskName()
		}
		if err := win.CreateStartupTask(name, product.Name+" 背景同步：電腦開機後、登入前也持續同步。", *user, exe); err != nil {
			win.Message(product.Name, "無法建立開機工作："+err.Error())
			os.Exit(1)
		}
	case *removeService:
		name := *task
		if name == "" || !strings.HasPrefix(name, product.Name) {
			name = taskName()
		}
		_ = win.DeleteStartupTask(name)
	case *uninstall:
		removeApp(install)
	case *service:
		runService(install)
	// The Windows Installer package runs these (from its own temporary copy, never installing).
	case *stopAll:
		stopEverything(install)
	case *msiUninstall:
		removeForInstaller(install)
	case !install.Running() && !*portable && *after == 0 && app.Profile() == "":
		// Only a plain start of a downloaded copy installs (never a restart,
		// never a test profile, which would take the installed copy's place).
		stopBackground := func() {
			if remote, err := app.Connect(app.DataDir()); err == nil {
				remote.Quit()
				win.WaitForExit(remote.Info().PID, 15*time.Second)
			}
		}
		if err := install.Setup(stopBackground); err != nil {
			win.Message(product.Name, "安裝失敗："+err.Error())
			return
		}
		// The installed copy runs from now on; the startup task points at it.
		askBackground(install)
		_ = win.StartDetached(install.Exe(), "--started")
	default:
		// After the Windows Installer package installs it: the startup task question, once.
		if *started && install.Running() {
			askBackground(install)
		}
		runIcon(install, *background, *portable || !install.Running())
	}
}

// taskName is the startup task's name (a test profile has its own).
func taskName() string {
	if profile := app.Profile(); profile != "" {
		return product.Name + "-" + profile
	}
	return product.Name
}

// enableBackground makes the startup task, asking for an administrator's approval.
func enableBackground(install win.Install, exe string) error {
	sid, err := win.CurrentUserSID()
	if err != nil {
		return err
	}
	arguments := []string{"--install-service", "--user", sid, "--task", taskName()}
	if !install.Running() {
		arguments = append(arguments, "--portable")
	}
	if err := win.RunElevated(exe, arguments); err != nil {
		return err
	}
	install.SetBackgroundInstalled(true)
	return nil
}

// updatesOn: this copy keeps itself up to date (the installed copy of a
// released version; a test copy only when asked).
func updatesOn(install win.Install) bool {
	if strings.Contains(version, "-dev") {
		return false
	}
	return install.Running() || os.Getenv("FOLDERSYNC_UPDATE_TEST") != ""
}

// ---- the background program ------------------------------------------------------

func runService(install win.Install) {
	dir := app.DataDir()
	_ = os.MkdirAll(dir, 0o700)
	// One background program per user: a second one (the startup task's
	// five-minute check, or a restart racing the old copy) ends here.
	var release func()
	var err error
	for attempt := 0; attempt < 30; attempt++ {
		if release, err = win.LockFile(filepath.Join(dir, "service.lock")); err == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if err != nil {
		return
	}
	defer release()
	exe, _ := os.Executable()
	update.Tidy(exe)
	logger := openLog("service", dir)
	// Ended from the notification icon: the startup task's checks do not
	// bring it back; starting FolderSync again (or signing in) does.
	if app.Stopped(dir) {
		logger.Info("not starting: FolderSync was ended from its icon")
		return
	}
	logger.Info("the background program starts", "version", version, "pid", os.Getpid())
	// The settings show whether the startup task exists: a lost note is found again.
	if !install.BackgroundInstalled() && win.StartupTaskExists(taskName()) {
		install.SetBackgroundInstalled(true)
	}

	var shell engine.Shell
	var explorerShell *explorer.Explorer
	if explorer.Available() {
		explorerShell = explorerFor(exe+",0", logger)
		shell = explorerShell
	}
	runner, err := app.NewRunner(dir, shell, logger)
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
		Installed: func(latest string) {
			logger.Info("a new version is in place; restarting", "version", latest)
			finish(true)
		},
	}
	enabled := updatesOn(install)
	runner.Version = version
	runner.BackgroundInstalled = install.BackgroundInstalled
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
	settings, err := app.StartSettings(runner, app.Desktop{
		Forget: func(folder engine.FolderConfig) {
			if explorerShell != nil {
				_ = explorerShell.Remove(folder)
			}
		},
	})
	if err != nil {
		logger.Error("the settings actions cannot start", "err", err)
		return
	}
	settings.OnQuit = func() { finish(false) }
	settings.CheckUpdate = func() (warning, err error) {
		if !enabled {
			return nil, errors.New("這個版本不會自動更新")
		}
		installed, err := updater.Check(ctx)
		if err != nil {
			return nil, errors.New("檢查更新失敗：" + err.Error())
		}
		if !installed {
			return errors.New("已是最新版本（" + version + "）"), nil
		}
		return errors.New("已下載新版本，正在重新啟動"), nil
	}
	runner.Start()
	if err := app.PublishService(dir, settings, version); err != nil {
		logger.Error("the background program cannot announce itself", "err", err)
	}
	if enabled {
		go updater.Run(ctx, updateEvery)
	}
	// Announced again now and then: the settings window finds this program
	// by service.json, so a removed or overwritten file is put back.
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
	if again {
		if err := win.StartDetached(exe, "--service", "--after", fmt.Sprint(os.Getpid())); err != nil {
			logger.Error("the new version did not start", "err", err)
		}
	}
	logger.Info("the background program ends", "restart", again)
}

// ---- the notification icon and the settings window -------------------------------

// backend is the background program as the window sees it: reconnected
// when the background program restarts (an update) on a new address.
type backend struct {
	mu     sync.Mutex
	remote *app.Remote
}

func (b *backend) get() *app.Remote {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.remote
}

func (b *backend) State() app.State { return b.get().State() }

func (b *backend) Do(action string, request app.Request) (warning, err error) {
	return b.get().Do(action, request)
}

// connect reaches the background program, starting it if it is not running.
func connect(dir, exe string, wait time.Duration) (*app.Remote, error) {
	if remote, err := app.Connect(dir); err == nil {
		return remote, nil
	}
	_ = win.StartDetached(exe, "--service")
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		time.Sleep(500 * time.Millisecond)
		if remote, err := app.Connect(dir); err == nil {
			return remote, nil
		}
	}
	return nil, errors.New("背景程式沒有啟動")
}

func runIcon(install win.Install, background, portable bool) {
	claim := install
	if profile := app.Profile(); profile != "" {
		claim.Name += "-" + profile // a test profile is its own running copy
	}
	instance, err := claim.Claim()
	if errors.Is(err, win.ErrAlreadyRunning) {
		// Already running: bring up its settings window instead of starting another copy.
		if !background {
			claim.AskToShow()
		}
		return
	}
	if err != nil {
		win.Message(product.Name, "無法啟動："+err.Error())
		return
	}
	defer instance.Release()
	exe, _ := os.Executable()
	update.Tidy(exe)
	dir := app.DataDir()
	logger := openLog("icon", app.DataDir())
	// Starting FolderSync (or signing in) undoes "End FolderSync".
	app.ClearStopped(dir)

	remote, err := connect(dir, exe, 20*time.Second)
	if err != nil {
		win.Message(product.Name, "無法啟動同步："+err.Error())
		return
	}
	// A background program of another version (left from before an install over it) is replaced by this one's.
	if remote.Info().Version != version && !update.Newer(remote.Info().Version, version) {
		remote.Quit()
		win.WaitForExit(remote.Info().PID, 15*time.Second)
		if remote, err = connect(dir, exe, 20*time.Second); err != nil {
			win.Message(product.Name, "無法啟動同步："+err.Error())
			return
		}
	}
	link := &backend{remote: remote}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go remote.Follow(ctx)

	// Show sync state in File Explorer: the sync roots are registered from the signed-in session.
	var explorerShell *explorer.Explorer
	if explorer.Available() {
		explorerShell = explorerFor(exe+",0", logger)
	}

	window := ui.New(link, win.AppIcon(false))
	window.EnableBackground = func() error {
		target := install.Exe()
		if !install.Running() {
			target = exe
		}
		return enableBackground(install, target)
	}
	tray := &win.Tray{Icon: win.AppIcon(false)}
	openSettings := func(tab int) func() {
		return func() { tray.OnUI(func() { window.Show(tab) }) }
	}
	tray.OnOpen = openSettings(-1)
	instance.OnShowRequested(openSettings(-1))
	if !background || remote.State().Room == "" {
		openSettings(ui.TabGeneral)()
	}
	tray.Menu = func() []win.MenuItem {
		state := link.State()
		// The version on top: after an automatic update it shows the new one.
		items := []win.MenuItem{{Title: product.Name + " " + shownVersion(state), Disabled: true}, {Title: summary(state), Disabled: true}}
		if state.Sync.Pending > 0 {
			items = append(items, win.MenuItem{Title: fmt.Sprintf("同步中 %d 個檔案", state.Sync.Pending), Disabled: true})
		}
		// The network, how the connected devices are reached, and today's relay allowance.
		items = append(items, win.MenuItem{Separator: true}, win.MenuItem{Title: networkLine(state), Disabled: true})
		if line := connectionsLine(state); line != "" {
			items = append(items, win.MenuItem{Title: line, Disabled: true})
		}
		if state.RelayLimit > 0 {
			items = append(items, win.MenuItem{Title: relayLine(state), ShowBar: true, Bar: relayShare(state)})
		}
		if state.RelayQuota {
			items = append(items, win.MenuItem{Title: app.RelayQuotaText, Disabled: true})
		}
		items = append(items, win.MenuItem{Title: "檢查網路連線…", Action: func() { go checkConnection(link) }})
		items = append(items, win.MenuItem{Separator: true}, win.MenuItem{Title: "開啟設定", Action: openSettings(-1)})
		// Every synced folder, and where other computers' folders are kept.
		var places []win.MenuItem
		for _, folder := range state.Folders {
			path := folder.Path
			places = append(places, win.MenuItem{Title: folder.Name + "\t" + path, Action: func() { win.Open(path) }})
		}
		if len(places) > 0 {
			places = append(places, win.MenuItem{Separator: true})
		}
		acceptRoot := state.AcceptRoot
		places = append(places, win.MenuItem{Title: "其他電腦同步過來的資料夾\t" + acceptRoot, Action: func() { _ = os.MkdirAll(acceptRoot, 0o755); win.Open(acceptRoot) }})
		items = append(items, win.MenuItem{Title: "開啟資料夾位置", Items: places})
		items = append(items,
			win.MenuItem{Title: "新增同步資料夾…", Action: openSettings(ui.TabFolders)},
			win.MenuItem{Title: "分享連結…", Action: openSettings(ui.TabShares)},
		)
		if state.Web != "" {
			web := state.Web
			items = append(items, win.MenuItem{Title: "開啟網頁版", Action: func() { win.Open(web) }})
		}
		items = append(items, win.MenuItem{Separator: true}, win.MenuItem{Title: "結束 " + product.Name + "（停止同步）", Action: func() {
			// Everything stops, the background program too, until FolderSync is started again.
			app.MarkStopped(dir)
			current := link.get()
			current.Quit()
			win.WaitForExit(current.Info().PID, 10*time.Second)
			tray.Quit()
		}})
		return items
	}
	go func() {
		registered := map[string]bool{}
		receivedAt := ""
		down := time.Time{}
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
			current := link.get()
			if !current.Alive() {
				// The background program restarted (an update) or ended: find it again, or start it.
				if next, err := app.Connect(dir); err == nil && next.Info().PID != current.Info().PID {
					link.mu.Lock()
					link.remote = next
					link.mu.Unlock()
					go next.Follow(ctx)
					current, down = next, time.Time{}
				} else if down.IsZero() {
					down = time.Now()
				} else if time.Since(down) > 15*time.Second {
					_ = win.StartDetached(exe, "--service")
					down = time.Now()
				}
			}
			// A newer version is installed (the background program updated it): this window restarts as it.
			if info := current.Info(); update.Newer(info.Version, version) {
				logger.Info("restarting as the new version", "version", info.Version)
				arguments := []string{"--background", "--after", fmt.Sprint(os.Getpid())}
				if portable {
					arguments = append(arguments, "--portable") // as this copy was started: never the installer
				}
				if win.StartDetached(exe, arguments...) == nil {
					tray.Quit()
					return
				}
			}
			state := current.State()
			if explorerShell != nil {
				if state.AcceptRoot != receivedAt {
					// The received folders show as one entry, at their (new) place.
					receivedAt = state.AcceptRoot
					explorerShell.SetReceived(receivedAt)
					registered = map[string]bool{}
				}
				for _, folder := range state.Folders {
					if !registered[folder.ID] {
						registered[folder.ID] = explorerShell.Prepare(folder) == nil
					}
				}
			}
			tip := product.Name + " " + shownVersion(state) + "\n" + summary(state)
			if state.Sync.Pending > 0 {
				tip += fmt.Sprintf("\n同步中 %d 個檔案", state.Sync.Pending)
			}
			if state.RelayLimit > 0 {
				tip += "\n今日中繼 " + bytesText(state.RelayUsed) + " / " + bytesText(state.RelayLimit)
			}
			if state.RelayQuota {
				tip += "\n" + app.RelayQuotaText
			}
			tray.SetTooltip(tip)
		}
	}()
	go func() {
		<-instance.QuitRequested()
		tray.Quit()
	}()
	if err := tray.Run(ctx); err != nil {
		logger.Error("the notification icon failed", "err", err)
	}
}

// shownVersion is the background program's version (the one doing the work),
// or this program's while that is not known yet.
func shownVersion(state app.State) string {
	if state.Version != "" {
		return state.Version
	}
	return version
}

// networkLine says what this network allows (the background program checks it).
func networkLine(state app.State) string {
	switch {
	case state.Network.Checked == 0:
		return "網路：檢測中…"
	case state.Network.Kind == netcheck.Direct:
		return "網路：可直接連線"
	case state.Network.Kind == netcheck.Restricted:
		return "網路：直連受限（對方網路也受限時會經由中繼）"
	case state.Network.Kind == netcheck.Blocked:
		return "網路：UDP 被封鎖，連線都會經由中繼"
	default:
		return "網路：無法連上伺服器"
	}
}

// checkConnection runs a full check (the network, the site and each relay
// route) and shows what it found; the same five lines as the web page's
// connection check (connection-check.html).
func checkConnection(link *backend) {
	before := link.State().Network.RoutesChecked
	if _, err := link.Do("api/network/check", app.Request{Full: true}); err != nil {
		win.Message(product.Name, "無法檢查網路連線："+err.Error())
		return
	}
	deadline := time.Now().Add(70 * time.Second)
	state := link.State()
	for time.Now().Before(deadline) && (state.Network.Checking || state.Network.RoutesChecked == before) {
		time.Sleep(500 * time.Millisecond)
		state = link.State()
	}
	win.Message(product.Name+" 網路連線檢查", app.ConnectionReport(state.Network))
}

// connectionsLine counts the connected devices by how they are reached ("" with none).
func connectionsLine(state app.State) string {
	direct, relayed := 0, 0
	for _, device := range state.Sync.Devices {
		if device.Relayed {
			relayed++
		} else {
			direct++
		}
	}
	switch {
	case direct+relayed == 0:
		return ""
	case relayed == 0:
		return fmt.Sprintf("連線：%d 台都是直接連線", direct)
	default:
		return fmt.Sprintf("連線：%d 台直接連線、%d 台經由中繼", direct, relayed)
	}
}

// relayShare is how much of today's relay allowance is used (0–1).
func relayShare(state app.State) float64 {
	if state.RelayLimit <= 0 {
		return 0
	}
	share := float64(state.RelayUsed) / float64(state.RelayLimit)
	if share > 1 {
		share = 1
	}
	return share
}

// relayLine is the text above the relay bar: 今日中繼 600 MB / 2.0 GB（30%）.
func relayLine(state app.State) string {
	return fmt.Sprintf("今日中繼 %s / %s（%d%%）", bytesText(state.RelayUsed), bytesText(state.RelayLimit), int(relayShare(state)*100))
}

func bytesText(bytes int64) string {
	switch {
	case bytes >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(bytes)/(1<<30))
	case bytes >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(bytes)/(1<<20))
	default:
		return fmt.Sprintf("%d KB", bytes/1024)
	}
}

func summary(state app.State) string {
	switch {
	case state.Room == "":
		return "尚未加入房間"
	case len(state.Sync.Devices) == 0:
		return "房間 " + state.Room + " · 等待其他電腦"
	default:
		return fmt.Sprintf("房間 %s · %d 台電腦連線中", state.Room, len(state.Sync.Devices))
	}
}

// openLog writes to a log file in the app data folder, started afresh when
// it passes 5 MB. A crash of this process, and the errors it logs, are sent
// to the website (package report) unless that is turned off.
func openLog(name, dir string) *slog.Logger {
	_ = os.MkdirAll(dir, 0o700)
	path := filepath.Join(dir, "log.txt")
	if name == "icon" {
		path = filepath.Join(dir, "log-icon.txt")
	}
	reporter := newReporter(dir, name, path)
	if reporter != nil {
		reporter.CatchCrashes() // before this run writes to the log: its last lines are still the crashed run's
	}
	if info, err := os.Stat(path); err == nil && info.Size() > 5<<20 {
		_ = os.Rename(path, path+".1")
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

// newReporter sends this process's crashes and errors, with the settings'
// private words taken out. Not for a build under development or a test
// profile (unless FOLDERSYNC_REPORT_TEST asks), so tests do not fill the list.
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

// askBackground makes the startup task right after installing (the program
// runs before sign-in like a service), once: no question of ours, only
// Windows' own administrator confirmation, which a task that runs before
// sign-in requires. Declined, it is not asked again; the settings window
// still offers it.
func askBackground(install win.Install) {
	if install.BackgroundInstalled() || install.AskedBackground() {
		return
	}
	// The task may be there although its note was lost (an earlier version's Apps entry).
	if win.StartupTaskExists(taskName()) {
		install.SetBackgroundInstalled(true)
		return
	}
	install.SetAskedBackground()
	_ = enableBackground(install, install.Exe())
}

// stopEverything ends the background program (it may run in another
// session, before sign-in) and the icon, and waits for them.
func stopEverything(install win.Install) {
	install.KeepBackgroundNote()
	if remote, err := app.Connect(app.DataDir()); err == nil {
		remote.Quit()
		win.WaitForExit(remote.Info().PID, 15*time.Second)
	}
	install.AskToQuit(10 * time.Second)
}

// removeForInstaller undoes what the app set up itself (the startup task,
// File Explorer's sync roots) when the Windows Installer package removes it;
// the package removes the files, shortcut and registry entries.
func removeForInstaller(install win.Install) {
	stopEverything(install)
	if install.BackgroundInstalled() {
		self, _ := os.Executable()
		if err := win.RunElevated(self, []string{"--remove-service", "--task", taskName()}); err == nil {
			install.SetBackgroundInstalled(false)
		}
	}
	if config, err := app.LoadConfig(app.DataDir()); err == nil && explorer.Available() {
		forgetAll(config)
	}
}

// forgetAll takes every File Explorer entry of the app away (the files stay).
func forgetAll(config *app.Config) {
	shell := explorerFor("", nil)
	shell.SetReceived(config.AcceptRoot)
	for _, folder := range config.Folders {
		_ = shell.Remove(folder)
	}
	shell.ReleaseReceived()
}

func removeApp(install win.Install) {
	dir := app.DataDir()
	if remote, err := app.Connect(dir); err == nil {
		remote.Quit()
		win.WaitForExit(remote.Info().PID, 15*time.Second)
	}
	install.AskToQuit(10 * time.Second)
	if install.BackgroundInstalled() {
		self, _ := os.Executable()
		if err := win.RunElevated(self, []string{"--remove-service", "--task", taskName()}); err == nil {
			install.SetBackgroundInstalled(false)
		}
	}
	if config, err := app.LoadConfig(dir); err == nil && explorer.Available() {
		forgetAll(config)
	}
	if err := install.Remove(); err != nil {
		win.Message(product.Name, "移除時發生問題："+err.Error())
		return
	}
	win.Message(product.Name, product.Name+" 已移除。同步過的資料夾和裡面的檔案都還在原處。")
}

// explorerFor shows this copy's folders in File Explorer. A test profile's
// folders are registered with the Cloud Files API alone: they work the same
// but are not added to the navigation pane (owner, 2026-12-02: test runs had
// left their folders there).
func explorerFor(icon string, logger *slog.Logger) *explorer.Explorer {
	return &explorer.Explorer{Provider: providerName(), Icon: icon, Version: version, Logger: logger, LowLevel: app.Profile() != ""}
}

// providerName names this copy's sync roots (a test profile's are its own).
func providerName() string {
	if profile := app.Profile(); profile != "" {
		return product.Name + "-" + profile
	}
	return product.Name
}
