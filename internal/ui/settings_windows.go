//go:build windows

// Package ui is the settings window: Windows' own controls (internal/win)
// over the app's settings actions (app.Settings.Do), refreshed from the
// runner's state every second and a half.
package ui

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"streaming-cdn-sync/internal/app"
	"streaming-cdn-sync/internal/lang"
	"streaming-cdn-sync/internal/product"
	"streaming-cdn-sync/internal/win"
)

// Settings opens the window (one at a time) and keeps it current.
type Settings struct {
	backend app.Backend
	icon    []byte
	window  *window
	// EnableBackground makes the startup task (asks for an administrator's approval).
	EnableBackground func() error
}

// New prepares the settings window for a backend (the background program).
func New(backend app.Backend, icon []byte) *Settings {
	return &Settings{backend: backend, icon: icon}
}

// Show opens the window, or brings it to the front. It runs on the UI thread (Tray.OnUI).
func (s *Settings) Show(tab int) {
	if s.window == nil {
		w, err := s.build()
		if err != nil {
			win.Message(product.Name, lang.T("window_failed", err))
			return
		}
		s.window = w
	}
	if tab >= 0 {
		s.window.selectTab(tab)
	}
	s.window.w.Show()
	win.SetDialogOwner(s.window.w.Handle())
	s.window.refresh()
}

// The tabs, in order.
const (
	TabGeneral = iota
	TabFolders
	TabShares
	TabStorage
	TabDevices
)

type window struct {
	s     *Settings
	w     *win.Window
	nav   *win.Control
	title *win.Control
	// sections are the navigation's entries, in tab order.
	sections []string
	pages    [5][]*win.Control
	busy     bool

	// general
	deviceName, renameDevice                         *win.Control
	roomHeading, roomIntro, createRoom, joinLabel    *win.Control
	roomInput, joinRoom                              *win.Control
	roomCode, copyCode, roomNote, webLabel, webLink  *win.Control
	copyWeb, openWeb, leaveRoom, summary, deviceHead *win.Control
	nameLabel                                        *win.Control
	// The room's QR code for a phone (drawn at the screen's pixels, again
	// when the link or the size changes).
	phoneQR, phoneLabel *win.Control
	phoneShown          string
	phonePixels         int
	// folders
	folderIntro, folders, addFolder, openFolder, removeFolder, acceptRoot, moveAccept *win.Control
	// shares
	shareIntro, shares, createShare, stopShare, shareGroup            *win.Control
	linkLabel, link, copyLink, shareNameLabel, shareName, renameShare *win.Control
	accessLabel, access, expiryLabel, expiry, files, addFiles         *win.Control
	removeFile                                                        *win.Control
	// storage
	storageIntro, storageSummary, storageStatus, editStorage, disableStorage *win.Control
	storageLabels                                                            [6]*win.Control
	storageFields                                                            [6]*win.Control
	storageShare, saveStorage, cancelStorage, storageNote                    *win.Control
	editingStorage                                                           bool
	// devices
	devices, relay, devicesNote, checkNet, routes *win.Control
	netAsked                                      bool
	// the program
	programHead, version, checkUpdate, background, enableBackground, errorReports *win.Control

	state                 app.State
	lastWidth, lastHeight int
	expiryLabelNow        string
}

func (s *Settings) build() (*window, error) {
	w, err := win.NewWindow(lang.T("settings_title", product.Name), 960, 720, s.icon)
	if err != nil {
		return nil, err
	}
	v := &window{s: s, w: w}
	v.sections = []string{lang.T("tab_general"), lang.T("synced_folders"), lang.T("share_links"), lang.T("cloud_storage"), lang.T("tab_connections")}
	v.nav = w.Nav(v.sections)
	v.title = w.Large(v.sections[0])
	page := func(index int, controls ...*win.Control) {
		v.pages[index] = append(v.pages[index], controls...)
	}

	// ---- general
	v.deviceHead = w.Heading(lang.T("this_computer"))
	v.nameLabel = w.Label(lang.T("name"))
	v.deviceName = w.Edit(false, false)
	v.renameDevice = w.Button(lang.T("rename"), func() {
		v.run("api/device", app.Request{Name: v.deviceName.Text()}, "")
	})
	v.roomHeading = w.Heading(lang.T("room"))
	v.roomIntro = w.Label(lang.T("room_intro"))
	v.createRoom = w.Button(lang.T("create_room"), func() { v.run("api/room", app.Request{Create: true}, "") })
	v.joinLabel = w.Label(lang.T("or_join_with_code"))
	v.roomInput = w.Edit(false, false)
	v.joinRoom = w.Button(lang.T("join"), func() { v.run("api/room", app.Request{Room: v.roomInput.Text()}, "") })
	v.roomCode = w.Large("")
	v.copyCode = w.Button(lang.T("copy_code"), func() { v.copy(v.state.Room) })
	v.roomNote = w.Label(lang.T("room_note"))
	v.phoneQR = w.Picture()
	v.phoneLabel = w.Label(lang.T("phone_short"))
	v.webLabel = w.Label(lang.T("web_label"))
	v.webLink = w.Edit(false, true)
	v.copyWeb = w.Button(lang.T("copy_address"), func() { v.copy(v.state.Web) })
	v.openWeb = w.Button(lang.T("open_web"), func() { win.Open(v.state.Web) })
	v.leaveRoom = w.Button(lang.T("leave_room")+"…", func() {
		if w.Message(product.Name, lang.T("leave_ask"), true) {
			v.run("api/leave", app.Request{}, "")
		}
	})
	v.summary = w.Label("")
	v.programHead = w.Heading(lang.T("program"))
	v.version = w.Label("")
	v.checkUpdate = w.Button(lang.T("check_update"), func() { v.run("api/update/check", app.Request{}, "") })
	v.background = w.Label("")
	v.enableBackground = w.Button(lang.T("enable_background")+"…", func() {
		if s.EnableBackground == nil || v.busy {
			return
		}
		v.busy = true
		go func() {
			err := s.EnableBackground()
			w.Post(func() {
				v.busy = false
				if err != nil && !errors.Is(err, win.ErrDeclined) {
					w.Warn(product.Name, lang.T("startup_task_failed", err))
				}
				v.refresh()
			})
		}()
	})
	v.errorReports = w.Check(lang.T("error_reports"))
	v.errorReports.OnClick = func() { v.run("api/error-reports", app.Request{On: v.errorReports.Checked()}, "") }
	page(TabGeneral, v.programHead, v.version, v.checkUpdate, v.background, v.enableBackground, v.errorReports, v.deviceHead, v.nameLabel, v.deviceName, v.renameDevice, v.roomHeading, v.roomIntro, v.createRoom, v.joinLabel,
		v.roomInput, v.joinRoom, v.roomCode, v.copyCode, v.roomNote, v.phoneQR, v.phoneLabel, v.webLabel, v.webLink, v.copyWeb, v.openWeb, v.leaveRoom, v.summary)

	// ---- folders
	v.folderIntro = w.Label(lang.T("folders_intro"))
	v.folders = w.List([]string{lang.T("name"), lang.T("status"), lang.T("files"), lang.T("location")}, []int{3, 4, 1, 5})
	v.folders.OnChange = v.enableFolderButtons
	v.folders.OnDouble = v.openSelectedFolder
	v.addFolder = w.Button(lang.T("add_folder")+"…", func() { v.run("api/folders/add", app.Request{}, "") })
	v.openFolder = w.Button(lang.T("open_in_explorer"), v.openSelectedFolder)
	v.removeFolder = w.Button(lang.T("stop_sync")+"…", func() {
		id := v.folders.SelectedKey()
		if id != "" && w.Message(product.Name, lang.T("stop_sync_ask"), true) {
			v.run("api/folders/remove", app.Request{ID: id}, "")
		}
	})
	v.acceptRoot = w.Label("")
	v.moveAccept = w.Button(lang.T("change_place")+"…", func() { v.changeAcceptRoot() })
	page(TabFolders, v.folderIntro, v.folders, v.addFolder, v.openFolder, v.removeFolder, v.acceptRoot, v.moveAccept)

	// ---- shares
	v.shareIntro = w.Label(lang.T("share_intro"))
	v.shares = w.List([]string{lang.T("name"), lang.T("permission"), lang.T("expiry"), lang.T("files"), lang.T("viewing")}, []int{8, 4, 4, 3, 3})
	v.shares.OnChange = v.showShare
	v.createShare = w.Button(lang.T("create_share")+"…", func() { v.run("api/shares/create", app.Request{}, "") })
	v.stopShare = w.Button(lang.T("stop_sharing")+"…", func() {
		id := v.shares.SelectedKey()
		if id != "" && w.Message(product.Name, lang.T("stop_share_ask"), true) {
			v.run("api/shares/remove", app.Request{ID: id}, "")
		}
	})
	v.shareGroup = w.Group(lang.T("selected_link"))
	v.linkLabel = w.Label(lang.T("link"))
	v.link = w.Edit(false, true)
	v.copyLink = w.Button(lang.T("copy_link"), func() {
		if share := v.selectedShare(); share != nil {
			v.copy(share.Link)
		}
	})
	v.shareNameLabel = w.Label(lang.T("name"))
	v.shareName = w.Edit(false, false)
	v.renameShare = w.Button(lang.T("rename"), func() {
		if id := v.shares.SelectedKey(); id != "" {
			v.run("api/shares/update", app.Request{ID: id, Name: v.shareName.Text(), Days: -1}, "")
		}
	})
	v.accessLabel = w.Label(lang.T("permission"))
	v.access = w.Combo([]string{lang.T("read_only_long"), lang.T("can_edit_long")})
	v.access.OnChange = func() {
		if id := v.shares.SelectedKey(); id != "" {
			value := "read"
			if v.access.Selected() == 1 {
				value = "edit"
			}
			v.run("api/shares/update", app.Request{ID: id, Access: value, Days: -1}, "")
		}
	}
	v.expiryLabel = w.Label(lang.T("expiry"))
	v.expiry = w.Combo([]string{"", lang.T("make_never"), lang.T("expire_1"), lang.T("expire_7"), lang.T("expire_30")})
	v.expiry.OnChange = func() {
		days := []int{-1, 0, 1, 7, 30}[max(0, v.expiry.Selected())]
		if id := v.shares.SelectedKey(); id != "" && days >= 0 {
			v.expiryLabelNow = "" // shown again from the state after the change
			v.run("api/shares/update", app.Request{ID: id, Days: days}, "")
		}
	}
	v.files = w.List([]string{lang.T("file"), lang.T("status")}, []int{3, 1})
	v.addFiles = w.Button(lang.T("add_files")+"…", func() {
		if id := v.shares.SelectedKey(); id != "" {
			v.run("api/shares/add", app.Request{ID: id}, "")
		}
	})
	v.removeFile = w.Button(lang.T("remove_file"), func() {
		id, file := v.shares.SelectedKey(), v.files.SelectedKey()
		if id == "" || file == "" {
			return
		}
		folderID, path, _ := strings.Cut(file, "|")
		v.run("api/shares/remove-file", app.Request{ID: id, FolderID: folderID, Path: path}, "")
	})
	page(TabShares, v.shareIntro, v.shares, v.createShare, v.stopShare, v.shareGroup, v.linkLabel, v.link, v.copyLink,
		v.shareNameLabel, v.shareName, v.renameShare, v.accessLabel, v.access, v.expiryLabel, v.expiry, v.files, v.addFiles, v.removeFile)

	// ---- storage
	v.storageIntro = w.Label(lang.T("storage_intro"))
	v.storageSummary = w.Label("")
	v.storageStatus = w.Label("")
	v.editStorage = w.Button(lang.T("edit")+"…", func() { v.editingStorage = true; v.fillStorage(); v.layoutNow() })
	v.disableStorage = w.Button(lang.T("disable")+"…", func() {
		if w.Message(product.Name, lang.T("disable_ask"), true) {
			v.run("api/storage/remove", app.Request{}, "")
		}
	})
	for index, name := range []string{lang.T("storage_endpoint"), lang.T("storage_region"), "Bucket", lang.T("storage_folder"), "Access Key ID", "Secret Access Key"} {
		v.storageLabels[index] = w.Label(name)
		v.storageFields[index] = w.Edit(index == 5, false)
	}
	v.storageShare = w.Check(lang.T("storage_share"))
	v.storageShare.SetChecked(true)
	v.saveStorage = w.Button(lang.T("test_and_save"), func() {
		share := v.storageShare.Checked()
		f := v.storageFields
		v.run("api/storage/save", app.Request{Endpoint: f[0].Text(), Region: f[1].Text(), Bucket: f[2].Text(), Prefix: f[3].Text(),
			AccessKey: f[4].Text(), SecretKey: f[5].Text(), Share: &share}, lang.T("testing_storage"))
	})
	v.cancelStorage = w.Button(lang.T("cancel"), func() { v.editingStorage = false; v.layoutNow() })
	v.storageNote = w.Label("")
	page(TabStorage, v.storageIntro, v.storageSummary, v.storageStatus, v.editStorage, v.disableStorage, v.storageShare, v.saveStorage, v.cancelStorage, v.storageNote)
	for index := range v.storageLabels {
		page(TabStorage, v.storageLabels[index], v.storageFields[index])
	}

	// ---- devices
	v.devicesNote = w.Label(lang.T("devices_intro"))
	v.devices = w.List([]string{lang.T("name"), lang.T("connection")}, []int{3, 2})
	v.relay = w.Label("")
	v.checkNet = w.Button(lang.T("check_network"), func() {
		v.netAsked = true
		v.checkNet.Enable(false)
		v.checkNet.SetText(lang.T("checking"))
		v.run("api/network/check", app.Request{Full: true}, "")
	})
	v.routes = w.Label("")
	page(TabDevices, v.devicesNote, v.devices, v.checkNet, v.routes, v.relay)

	w.OnSize = v.layout
	w.OnTimer = v.refresh
	w.OnClose = func() { s.window = nil; win.SetDialogOwner(0) }
	w.StartTimer(1500)
	v.state = s.backend.State()
	v.fillStorage()
	return v, nil
}

func (v *window) selectTab(tab int) { v.nav.SelectIndex(tab); v.layoutNow() }

func (v *window) layoutNow() { v.layout(v.lastWidth, v.lastHeight) }

// run does an action off the window's thread (pickers and storage checks take a while), then refreshes.
func (v *window) run(action string, request app.Request, waiting string) {
	if v.busy {
		return
	}
	v.busy = true
	if waiting != "" {
		v.storageNote.SetText(waiting)
	}
	folders := v.state.Folders
	go func() {
		// Pickers run here, in the signed-in session; the chosen paths go with the request.
		switch action {
		case "api/folders/add":
			path, ok := win.PickFolder(lang.T("pick_sync_folder"))
			if !ok {
				v.w.Post(func() { v.busy = false })
				return
			}
			request.Paths = []string{path}
		case "api/shares/create", "api/shares/add":
			start := ""
			if len(folders) > 0 {
				start = folders[0].Path
			}
			paths, ok := win.PickFiles(lang.T("pick_share_files"), start)
			if !ok {
				v.w.Post(func() { v.busy = false })
				return
			}
			request.Paths = paths
		}
		warning, err := v.s.backend.Do(action, request)
		v.w.Post(func() {
			v.busy = false
			if action == "api/storage/save" {
				v.storageNote.SetText("")
				if err == nil {
					v.editingStorage = false
					v.storageFields[5].SetText("")
				}
			}
			if err != nil {
				v.w.Warn(product.Name, err.Error())
			} else if warning != nil {
				v.w.Message(product.Name, warning.Error(), false)
			}
			v.refresh()
			v.layoutNow()
		})
	}()
}

func (v *window) copy(text string) {
	if text == "" {
		return
	}
	if err := v.w.SetClipboard(text); err != nil {
		v.w.Warn(product.Name, err.Error())
	}
}

func (v *window) openSelectedFolder() {
	id := v.folders.SelectedKey()
	for _, folder := range v.state.Folders {
		if folder.ID == id {
			win.Open(folder.Path)
		}
	}
}

func (v *window) enableFolderButtons() {
	selected := v.folders.SelectedKey() != ""
	v.openFolder.Enable(selected)
	v.removeFolder.Enable(selected)
}

func (v *window) selectedShare() *app.ShareState {
	id := v.shares.SelectedKey()
	for index := range v.state.Shares {
		if v.state.Shares[index].ID == id {
			return &v.state.Shares[index]
		}
	}
	return nil
}

func (v *window) fillStorage() {
	storage := v.state.Storage
	values := []string{storage.Endpoint, storage.Region, storage.Bucket, storage.Prefix, "", ""}
	for index, value := range values {
		v.storageFields[index].SetText(value)
	}
	v.storageShare.SetChecked(storage.Share || !storage.Configured)
}

func size(bytes int64) string {
	switch {
	case bytes >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(bytes)/(1<<30))
	case bytes >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(bytes)/(1<<20))
	default:
		return fmt.Sprintf("%d KB", bytes/1024)
	}
}

// refresh shows the state now (a text box being typed in is left alone).
func (v *window) refresh() {
	state := v.s.backend.State()
	v.state = state
	inRoom := state.Room != ""

	// general
	if !v.deviceName.Focused() {
		v.deviceName.SetText(state.Device)
	}
	v.roomCode.SetText(state.Room)
	v.webLink.SetText(state.Web)
	if v.phonePixels > 0 {
		v.showPhoneQR(v.phonePixels)
	}
	switch {
	case !inRoom:
		v.summary.SetText(lang.T("not_in_room"))
	case len(state.Sync.Devices) == 0:
		v.summary.SetText(lang.T("no_devices"))
	default:
		v.summary.SetText(lang.T("devices_summary", len(state.Sync.Devices), state.Sync.Pending))
	}

	// folders
	status := map[string]string{}
	counts := map[string]string{}
	for _, folder := range state.Sync.Folders {
		switch {
		case folder.Pending > 0:
			status[folder.ID] = lang.T("syncing", folder.Pending)
		case folder.Incoming > 0:
			status[folder.ID] = lang.T("receiving", folder.Incoming)
		default:
			status[folder.ID] = lang.T("synced")
		}
		counts[folder.ID] = fmt.Sprint(folder.Files)
	}
	var keys []string
	var rows [][]string
	for _, folder := range state.Folders {
		state := status[folder.ID]
		if !inRoom {
			state = lang.T("not_in_room")
		}
		keys = append(keys, folder.ID)
		rows = append(rows, []string{folder.Name, state, counts[folder.ID], folder.Path})
	}
	v.folders.SetRows(keys, rows)
	v.enableFolderButtons()
	v.acceptRoot.SetText(acceptRootText(state))
	v.moveAccept.Enable(state.Moving == nil || !state.Moving.Active)

	// the program
	versionText := lang.T("version", state.Version)
	switch state.Update.State {
	case "current":
		versionText += " · " + lang.T("update_current")
	case "downloading":
		versionText += " · " + lang.T("update_downloading", state.Update.Latest)
	case "ready":
		versionText += " · " + lang.T("update_ready", state.Update.Latest)
	case "failed":
		versionText += " · " + lang.T("update_failed", state.Update.Error)
	}
	if state.Update.Checked > 0 {
		versionText += " · " + lang.T("checked_at", time.UnixMilli(state.Update.Checked).Format("01-02 15:04"))
	}
	updates := "update_auto"
	if state.Update.State == "off" {
		updates = "update_off"
	}
	v.version.SetText(versionText + "\n" + lang.T(updates))
	if state.Background {
		v.background.SetText(lang.T("background_on"))
	} else {
		v.background.SetText(lang.T("background_off"))
	}
	v.errorReports.SetChecked(state.ErrorReports)

	// shares
	keys, rows = nil, nil
	for _, share := range state.Shares {
		access := lang.T("read_only")
		if share.Access == "edit" {
			access = lang.T("can_edit")
		}
		expiry := lang.T("never_expires")
		switch {
		case share.Expired:
			expiry = lang.T("expired")
		case share.Expires != 0:
			expiry = lang.T("days_left", max(1, int(time.Until(time.UnixMilli(share.Expires)).Hours()/24+0.99)))
		}
		visitors := ""
		if share.Visitors > 0 {
			visitors = fmt.Sprint(share.Visitors)
		}
		keys = append(keys, share.ID)
		rows = append(rows, []string{share.Name, access, expiry, fmt.Sprint(len(share.Files)), visitors})
	}
	v.shares.SetRows(keys, rows)
	if v.shares.SelectedKey() == "" && len(keys) > 0 {
		v.shares.SelectIndex(0) // the details below always show a link
	}
	v.showShare()

	// storage
	storage := state.Storage
	cloud := state.Sync.Cloud
	if storage.Configured {
		summary := storage.Bucket
		if storage.Prefix != "" {
			summary += "/" + storage.Prefix
		}
		summary += " · " + storage.Endpoint + " · " + storage.AccessKey
		if storage.Share {
			summary += " · " + lang.T("storage_shared")
		}
		v.storageSummary.SetText(lang.T("pair", lang.T("in_use"), summary))
		switch {
		case !cloud.Enabled:
			v.storageStatus.SetText(lang.T("backup_after_join"))
		default:
			text := lang.T("backed_up", cloud.Stored)
			if cloud.Pending > 0 {
				text += " · " + lang.T("waiting_upload", cloud.Pending)
			}
			if cloud.Error != "" {
				text += " · " + lang.T("last_error", cloud.Error)
			}
			v.storageStatus.SetText(text)
		}
	}

	// devices
	keys, rows = nil, nil
	sorted := append(state.Sync.Devices[:0:0], state.Sync.Devices...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	for index, device := range sorted {
		how := lang.T("direct")
		if device.Relayed {
			how = lang.T("via_relay")
		}
		keys = append(keys, fmt.Sprint(index, device.Name))
		rows = append(rows, []string{device.Name, how})
	}
	v.devices.SetRows(keys, rows)
	if state.RelayLimit > 0 {
		text := app.NetworkText(state.Network) + "\n" + lang.T("relay_today", size(state.RelayUsed), size(state.RelayLimit), lang.ResetTime())
		if state.RelayQuota {
			text += "\n" + app.RelayQuotaText()
		}
		v.relay.SetText(text)
	}
	if !state.Network.Checking {
		v.netAsked = false
	}
	v.checkNet.Enable(!v.netAsked)
	if v.netAsked {
		v.checkNet.SetText(lang.T("checking"))
	} else {
		v.checkNet.SetText(lang.T("check_network"))
	}
	if state.Network.Routes != nil {
		v.routes.SetText(app.ConnectionReport(state.Network) + "\n" + lang.T("checked_at", time.UnixMilli(state.Network.RoutesChecked).Format("01-02 15:04")))
	} else {
		v.routes.SetText(lang.T("check_note"))
	}
	v.layout(v.lastWidth, v.lastHeight)
}

func (v *window) showShare() {
	share := v.selectedShare()
	selected := share != nil
	for _, c := range []*win.Control{v.link, v.copyLink, v.shareName, v.renameShare, v.access, v.expiry, v.files, v.addFiles, v.removeFile, v.stopShare} {
		c.Enable(selected)
	}
	if !selected {
		v.link.SetText("")
		v.files.SetRows(nil, nil)
		return
	}
	v.link.SetText(share.Link)
	if !v.shareName.Focused() {
		v.shareName.SetText(share.Name)
	}
	if share.Access == "edit" {
		v.access.Select(1)
	} else {
		v.access.Select(0)
	}
	current := lang.T("expiry_now", lang.T("never_expires"))
	switch {
	case share.Expired:
		current = lang.T("expiry_now", lang.T("expired"))
	case share.Expires != 0:
		current = lang.T("expiry_now", time.UnixMilli(share.Expires).Format("2006-01-02 15:04"))
	}
	if current != v.expiryLabelNow {
		// Rewritten only when it changes: rewriting closes the list if it is open.
		v.expiryLabelNow = current
		v.expiry.SetItems([]string{current, lang.T("make_never"), lang.T("expire_1"), lang.T("expire_7"), lang.T("expire_30")})
		v.expiry.Select(0)
	}
	names := map[string]string{}
	for _, folder := range v.state.Folders {
		names[folder.ID] = folder.Name
	}
	missing := map[string]bool{}
	for _, path := range share.Missing {
		missing[path] = true
	}
	var keys []string
	var rows [][]string
	for _, file := range share.Files {
		state := ""
		if missing[file.Path] {
			state = lang.T("file_missing")
		}
		keys = append(keys, file.FolderID+"|"+file.Path)
		rows = append(rows, []string{names[file.FolderID] + " / " + file.Path, state})
	}
	v.files.SetRows(keys, rows)
}

// acceptRootText: where other computers' folders are kept, the space left
// there, and a move to a new place while it runs (or how it ended).
func acceptRootText(state app.State) string {
	if moving := state.Moving; moving != nil && moving.Active {
		return lang.T("moving", moving.To, moving.Done, moving.Total)
	}
	text := lang.T("accept_root", state.AcceptRoot)
	if free, err := app.DiskFree(state.AcceptRoot); err == nil {
		text += " · " + lang.T("disk_left", size(free))
	}
	if moving := state.Moving; moving != nil && moving.Error != nil {
		text += "\n" + moving.Error.Error()
	}
	return text
}

// changeAcceptRoot picks a new place for other computers' folders and asks
// whether the ones already here move along (with the space it takes).
func (v *window) changeAcceptRoot() {
	if v.busy {
		return
	}
	state := v.state
	go func() {
		path, ok := win.PickFolder(lang.T("pick_accept_root"))
		if !ok {
			return
		}
		received := app.ReceivedFolders(app.Config{Folders: state.Folders, AcceptRoot: state.AcceptRoot})
		same := app.SameDrive(state.AcceptRoot, path)
		var need int64
		if !same {
			for _, folder := range received {
				need += app.FolderSize(folder.Path)
			}
		}
		free, _ := app.DiskFree(path)
		v.w.Post(func() {
			move := false
			if len(received) > 0 {
				if !same && need > free {
					if !v.w.Message(product.Name, lang.T("space_short", size(free), size(need)), true) {
						return
					}
				} else {
					question := lang.T("move_question", path, len(received))
					if same {
						question += "\n" + lang.T("move_same_disk")
					} else {
						question += "\n" + lang.T("move_other_disk", size(need), size(free))
					}
					question += "\n\n" + lang.T("move_yes_no")
					move = v.w.Message(product.Name, question, true)
				}
			}
			v.run("api/accept-root", app.Request{Paths: []string{path}, Move: move}, "")
		})
	}()
}

// showPhoneQR draws the room's QR code for a phone at pixels wide (or clears
// it out of a room), only when the link or the size changed.
func (v *window) showPhoneQR(pixels int) {
	link := v.state.Phone
	if link == v.phoneShown && pixels == v.phonePixels {
		return
	}
	v.phoneShown, v.phonePixels = link, pixels
	if link == "" {
		v.phoneQR.SetImage(nil)
		return
	}
	code, err := app.QRCode(link)
	if err != nil {
		v.phoneQR.SetImage(nil)
		return
	}
	picture, err := app.QRCodeImage(link, max(1, pixels/(code.Size+8)))
	if err != nil {
		picture = nil
	}
	v.phoneQR.SetImage(picture)
}
