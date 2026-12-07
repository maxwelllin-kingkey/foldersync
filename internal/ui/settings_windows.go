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
	"streaming-cdn-sync/internal/netcheck"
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
			win.Message(product.Name, "設定視窗無法開啟："+err.Error())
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
	pages [5][]*win.Control
	busy  bool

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
	w, err := win.NewWindow(product.Name+" 設定", 900, 640, s.icon)
	if err != nil {
		return nil, err
	}
	v := &window{s: s, w: w}
	v.nav = w.Nav(sections)
	v.title = w.Large(sections[0])
	page := func(index int, controls ...*win.Control) {
		v.pages[index] = append(v.pages[index], controls...)
	}

	// ---- general
	v.deviceHead = w.Heading("這台電腦")
	v.nameLabel = w.Label("名稱")
	v.deviceName = w.Edit(false, false)
	v.renameDevice = w.Button("更名", func() {
		v.run("api/device", app.Request{Name: v.deviceName.Text()}, "")
	})
	v.roomHeading = w.Heading("房間")
	v.roomIntro = w.Label("同一個房間代碼的電腦會互相同步。第一台電腦建立房間，其他電腦輸入同一個代碼加入。")
	v.createRoom = w.Button("建立新房間", func() { v.run("api/room", app.Request{Create: true}, "") })
	v.joinLabel = w.Label("或輸入房間代碼加入：")
	v.roomInput = w.Edit(false, false)
	v.joinRoom = w.Button("加入", func() { v.run("api/room", app.Request{Room: v.roomInput.Text()}, "") })
	v.roomCode = w.Large("")
	v.copyCode = w.Button("複製代碼", func() { v.copy(v.state.Room) })
	v.roomNote = w.Label("在其他電腦打開 FolderSync，輸入這個代碼就會加入。檔案只在你的裝置之間直接傳送，不經過也不存放在伺服器上。")
	v.phoneQR = w.Picture()
	v.phoneLabel = w.Label("用手機相機掃描加入")
	v.webLabel = w.Label("Mac 或其他裝置用瀏覽器開啟：")
	v.webLink = w.Edit(false, true)
	v.copyWeb = w.Button("複製網址", func() { v.copy(v.state.Web) })
	v.openWeb = w.Button("開啟網頁版", func() { win.Open(v.state.Web) })
	v.leaveRoom = w.Button("離開房間…", func() {
		if w.Message(product.Name, "要離開房間嗎？\n\n這台電腦會停止同步，但資料夾和檔案都會保留。", true) {
			v.run("api/leave", app.Request{}, "")
		}
	})
	v.summary = w.Label("")
	v.programHead = w.Heading("程式")
	v.version = w.Label("")
	v.checkUpdate = w.Button("立即檢查更新", func() { v.run("api/update/check", app.Request{}, "") })
	v.background = w.Label("")
	v.enableBackground = w.Button("啟用開機後背景同步…", func() {
		if s.EnableBackground == nil || v.busy {
			return
		}
		v.busy = true
		go func() {
			err := s.EnableBackground()
			w.Post(func() {
				v.busy = false
				if err != nil && !errors.Is(err, win.ErrDeclined) {
					w.Warn(product.Name, "無法建立開機工作："+err.Error())
				}
				v.refresh()
			})
		}()
	})
	v.errorReports = w.Check("出錯或停止運作時自動回報給我們（不含檔名、路徑、房間代碼與電腦名稱）")
	v.errorReports.OnClick = func() { v.run("api/error-reports", app.Request{On: v.errorReports.Checked()}, "") }
	page(TabGeneral, v.programHead, v.version, v.checkUpdate, v.background, v.enableBackground, v.errorReports, v.deviceHead, v.nameLabel, v.deviceName, v.renameDevice, v.roomHeading, v.roomIntro, v.createRoom, v.joinLabel,
		v.roomInput, v.joinRoom, v.roomCode, v.copyCode, v.roomNote, v.phoneQR, v.phoneLabel, v.webLabel, v.webLink, v.copyWeb, v.openWeb, v.leaveRoom, v.summary)

	// ---- folders
	v.folderIntro = w.Label("這些資料夾會和房間裡的其他電腦保持一致。新增的資料夾會同步到房間裡的所有電腦。")
	v.folders = w.List([]string{"名稱", "狀態", "檔案", "位置"}, []int{3, 3, 1, 7})
	v.folders.OnChange = v.enableFolderButtons
	v.folders.OnDouble = v.openSelectedFolder
	v.addFolder = w.Button("新增資料夾…", func() { v.run("api/folders/add", app.Request{}, "") })
	v.openFolder = w.Button("在檔案總管開啟", v.openSelectedFolder)
	v.removeFolder = w.Button("停止同步…", func() {
		id := v.folders.SelectedKey()
		if id != "" && w.Message(product.Name, "要停止同步這個資料夾嗎？\n\n資料夾裡的檔案會留在這台電腦上，只是不再同步。", true) {
			v.run("api/folders/remove", app.Request{ID: id}, "")
		}
	})
	v.acceptRoot = w.Label("")
	v.moveAccept = w.Button("更改位置…", func() { v.changeAcceptRoot() })
	page(TabFolders, v.folderIntro, v.folders, v.addFolder, v.openFolder, v.removeFolder, v.acceptRoot, v.moveAccept)

	// ---- shares
	v.shareIntro = w.Label("把同步資料夾裡的幾個檔案做成連結給別人：對方用瀏覽器打開就能下載，不需要安裝任何東西。可以設成唯讀，或讓對方上傳新版本。")
	v.shares = w.List([]string{"名稱", "權限", "到期", "檔案", "正在看"}, []int{5, 2, 2, 1, 1})
	v.shares.OnChange = v.showShare
	v.createShare = w.Button("建立分享連結…", func() { v.run("api/shares/create", app.Request{}, "") })
	v.stopShare = w.Button("停止分享…", func() {
		id := v.shares.SelectedKey()
		if id != "" && w.Message(product.Name, "要停止這個分享連結嗎？\n\n連結會立刻失效，檔案本身不受影響。", true) {
			v.run("api/shares/remove", app.Request{ID: id}, "")
		}
	})
	v.shareGroup = w.Group("選取的連結")
	v.linkLabel = w.Label("連結")
	v.link = w.Edit(false, true)
	v.copyLink = w.Button("複製連結", func() {
		if share := v.selectedShare(); share != nil {
			v.copy(share.Link)
		}
	})
	v.shareNameLabel = w.Label("名稱")
	v.shareName = w.Edit(false, false)
	v.renameShare = w.Button("更名", func() {
		if id := v.shares.SelectedKey(); id != "" {
			v.run("api/shares/update", app.Request{ID: id, Name: v.shareName.Text(), Days: -1}, "")
		}
	})
	v.accessLabel = w.Label("權限")
	v.access = w.Combo([]string{"唯讀：只能下載", "可修改：能上傳新版本"})
	v.access.OnChange = func() {
		if id := v.shares.SelectedKey(); id != "" {
			value := "read"
			if v.access.Selected() == 1 {
				value = "edit"
			}
			v.run("api/shares/update", app.Request{ID: id, Access: value, Days: -1}, "")
		}
	}
	v.expiryLabel = w.Label("到期")
	v.expiry = w.Combo([]string{"", "改成永不到期", "1 天後到期", "7 天後到期", "30 天後到期"})
	v.expiry.OnChange = func() {
		days := []int{-1, 0, 1, 7, 30}[max(0, v.expiry.Selected())]
		if id := v.shares.SelectedKey(); id != "" && days >= 0 {
			v.expiryLabelNow = "" // shown again from the state after the change
			v.run("api/shares/update", app.Request{ID: id, Days: days}, "")
		}
	}
	v.files = w.List([]string{"檔案", "狀態"}, []int{5, 1})
	v.addFiles = w.Button("加入檔案…", func() {
		if id := v.shares.SelectedKey(); id != "" {
			v.run("api/shares/add", app.Request{ID: id}, "")
		}
	})
	v.removeFile = w.Button("移除選取的檔案", func() {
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
	v.storageIntro = w.Label("選填。填入你自己的 S3 相容儲存空間（Amazon S3 或其他支援 S3 API 的服務），檔案會照原樣備份到裡面。無法直接連線的電腦、網頁和分享連結改從這裡下載，不經過中繼；所有電腦都關機時，分享連結也能從這裡下載。費用由你的儲存空間帳號支付。金鑰只存在這台電腦（以 Windows 帳號加密），不會送到網頁或伺服器。")
	v.storageSummary = w.Label("")
	v.storageStatus = w.Label("")
	v.editStorage = w.Button("修改…", func() { v.editingStorage = true; v.fillStorage(); v.layoutNow() })
	v.disableStorage = w.Button("停用…", func() {
		if w.Message(product.Name, "要停用雲端儲存空間嗎？\n\n已經備份的檔案會留在儲存空間裡。", true) {
			v.run("api/storage/remove", app.Request{}, "")
		}
	})
	for index, name := range []string{"服務端點", "區域（選填）", "Bucket", "資料夾（選填）", "Access Key ID", "Secret Access Key"} {
		v.storageLabels[index] = w.Label(name)
		v.storageFields[index] = w.Edit(index == 5, false)
	}
	v.storageShare = w.Check("讓同一個房間的其他電腦也使用這個儲存空間（不會給網頁）")
	v.storageShare.SetChecked(true)
	v.saveStorage = w.Button("測試並儲存", func() {
		share := v.storageShare.Checked()
		f := v.storageFields
		v.run("api/storage/save", app.Request{Endpoint: f[0].Text(), Region: f[1].Text(), Bucket: f[2].Text(), Prefix: f[3].Text(),
			AccessKey: f[4].Text(), SecretKey: f[5].Text(), Share: &share}, "測試儲存空間中…")
	})
	v.cancelStorage = w.Button("取消", func() { v.editingStorage = false; v.layoutNow() })
	v.storageNote = w.Label("")
	page(TabStorage, v.storageIntro, v.storageSummary, v.storageStatus, v.editStorage, v.disableStorage, v.storageShare, v.saveStorage, v.cancelStorage, v.storageNote)
	for index := range v.storageLabels {
		page(TabStorage, v.storageLabels[index], v.storageFields[index])
	}

	// ---- devices
	v.devicesNote = w.Label("房間裡現在連線的電腦和網頁。直接連線不受限制；經由中繼的連線有每日額度，設定雲端儲存空間後檔案改走儲存空間。")
	v.devices = w.List([]string{"名稱", "連線方式"}, []int{3, 2})
	v.relay = w.Label("")
	v.checkNet = w.Button("檢查網路連線", func() {
		v.netAsked = true
		v.checkNet.Enable(false)
		v.checkNet.SetText("檢查中…（約 20 秒）")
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

// sections are the navigation's entries, in tab order.
var sections = []string{"一般", "同步資料夾", "分享連結", "雲端儲存空間", "連線"}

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
			path, ok := win.PickFolder("選擇要同步的資料夾")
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
			paths, ok := win.PickFiles("選擇要分享的檔案（可以多選）", start)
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
		v.summary.SetText("還沒有加入房間。")
	case len(state.Sync.Devices) == 0:
		v.summary.SetText("目前沒有其他電腦或網頁在線上。其他電腦開機並加入同一個房間後，就會自動連上並同步。")
	default:
		v.summary.SetText(fmt.Sprintf("%d 台電腦或網頁連線中，%d 個檔案等待同步。", len(state.Sync.Devices), state.Sync.Pending))
	}

	// folders
	status := map[string]string{}
	counts := map[string]string{}
	for _, folder := range state.Sync.Folders {
		switch {
		case folder.Pending > 0:
			status[folder.ID] = fmt.Sprintf("同步中 %d 個檔案", folder.Pending)
		case folder.Incoming > 0:
			status[folder.ID] = fmt.Sprintf("接收中 %d 個檔案", folder.Incoming)
		default:
			status[folder.ID] = "已同步"
		}
		counts[folder.ID] = fmt.Sprint(folder.Files)
	}
	var keys []string
	var rows [][]string
	for _, folder := range state.Folders {
		state := status[folder.ID]
		if !inRoom {
			state = "未加入房間"
		}
		keys = append(keys, folder.ID)
		rows = append(rows, []string{folder.Name, state, counts[folder.ID], folder.Path})
	}
	v.folders.SetRows(keys, rows)
	v.enableFolderButtons()
	v.acceptRoot.SetText(acceptRootText(state))
	v.moveAccept.Enable(state.Moving == nil || !state.Moving.Active)

	// the program
	versionText := "版本 " + state.Version
	switch state.Update.State {
	case "current":
		versionText += " · 已是最新版本"
	case "downloading":
		versionText += " · 正在下載新版本 " + state.Update.Latest
	case "ready":
		versionText += " · 已更新到 " + state.Update.Latest + "，重新啟動中"
	case "failed":
		versionText += " · 上次檢查更新失敗：" + state.Update.Error
	case "off":
		versionText += " · 這個版本不會自動更新"
	}
	if state.Update.Checked > 0 {
		versionText += "（" + time.UnixMilli(state.Update.Checked).Format("01-02 15:04") + " 檢查）"
	}
	if state.Update.State != "off" {
		versionText += "。官網發布新版本時會自動下載並更新"
	}
	v.version.SetText(versionText + "。")
	if state.Background {
		v.background.SetText("背景同步：已啟用。電腦開機後、還沒登入時也會同步。")
	} else {
		v.background.SetText("背景同步：未啟用。目前要登入 Windows 後才會同步；啟用時需要系統管理員確認一次。")
	}
	v.errorReports.SetChecked(state.ErrorReports)

	// shares
	keys, rows = nil, nil
	for _, share := range state.Shares {
		access := "唯讀"
		if share.Access == "edit" {
			access = "可修改"
		}
		expiry := "永不到期"
		switch {
		case share.Expired:
			expiry = "已到期"
		case share.Expires != 0:
			expiry = fmt.Sprintf("剩 %d 天", max(1, int(time.Until(time.UnixMilli(share.Expires)).Hours()/24+0.99)))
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
		summary := "使用中：" + storage.Bucket
		if storage.Prefix != "" {
			summary += "/" + storage.Prefix
		}
		summary += " · " + storage.Endpoint + " · " + storage.AccessKey
		if storage.Share {
			summary += " · 房間裡的電腦共用"
		}
		v.storageSummary.SetText(summary)
		switch {
		case !cloud.Enabled:
			v.storageStatus.SetText("加入房間後開始備份。")
		default:
			text := fmt.Sprintf("已備份 %d 個檔案", cloud.Stored)
			if cloud.Pending > 0 {
				text += fmt.Sprintf("，還有 %d 個等待上傳", cloud.Pending)
			}
			if cloud.Error != "" {
				text += "。最近一次錯誤：" + cloud.Error
			}
			v.storageStatus.SetText(text)
		}
	}

	// devices
	keys, rows = nil, nil
	sorted := append(state.Sync.Devices[:0:0], state.Sync.Devices...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	for index, device := range sorted {
		how := "直接連線"
		if device.Relayed {
			how = "經由中繼"
		}
		keys = append(keys, fmt.Sprint(index, device.Name))
		rows = append(rows, []string{device.Name, how})
	}
	v.devices.SetRows(keys, rows)
	if state.RelayLimit > 0 {
		text := networkText(state) + fmt.Sprintf("今日經由中繼傳送 %s，每日額度 %s（台灣時間早上 8 點重新計算）。直接連線和雲端儲存空間不受限制。", size(state.RelayUsed), size(state.RelayLimit))
		if state.RelayQuota {
			text += "\n" + app.RelayQuotaText
		}
		v.relay.SetText(text)
	}
	if !state.Network.Checking {
		v.netAsked = false
	}
	v.checkNet.Enable(!v.netAsked)
	if v.netAsked {
		v.checkNet.SetText("檢查中…（約 20 秒）")
	} else {
		v.checkNet.SetText("檢查網路連線")
	}
	if state.Network.Routes != nil {
		v.routes.SetText(app.ConnectionReport(state.Network) + "\n（" + time.UnixMilli(state.Network.RoutesChecked).Format("01-02 15:04") + " 檢查）")
	} else {
		v.routes.SetText("連不上房間裡的其他成員時，按「檢查網路連線」逐項測試網站、直連和各種中繼走法，找出被這個網路擋住的是哪一種。")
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
	current := "目前：永不到期"
	switch {
	case share.Expired:
		current = "目前：已到期"
	case share.Expires != 0:
		current = "目前：" + time.UnixMilli(share.Expires).Format("2006-01-02 15:04") + " 到期"
	}
	if current != v.expiryLabelNow {
		// Rewritten only when it changes: rewriting closes the list if it is open.
		v.expiryLabelNow = current
		v.expiry.SetItems([]string{current, "改成永不到期", "1 天後到期", "7 天後到期", "30 天後到期"})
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
			state = "找不到檔案"
		}
		keys = append(keys, file.FolderID+"|"+file.Path)
		rows = append(rows, []string{names[file.FolderID] + " / " + file.Path, state})
	}
	v.files.SetRows(keys, rows)
}

// networkText says what this network allows, as the first sentence of the connection page.
func networkText(state app.State) string {
	switch state.Network.Kind {
	case netcheck.Direct:
		return "這個網路可以直接連線。"
	case netcheck.Restricted:
		return "這個網路的直接連線受限：對方的網路也受限時會經由中繼。"
	case netcheck.Blocked:
		return "這個網路封鎖了 UDP，所有連線都會經由中繼。"
	case netcheck.Offline:
		return "目前連不上伺服器。"
	default:
		return "正在檢測網路。"
	}
}

// acceptRootText: where other computers' folders are kept, the space left
// there, and a move to a new place while it runs (or how it ended).
func acceptRootText(state app.State) string {
	if moving := state.Moving; moving != nil && moving.Active {
		return fmt.Sprintf("正在把收到的資料夾搬到 %s（%d / %d），搬完前暫停同步…", moving.To, moving.Done, moving.Total)
	}
	text := "其他電腦同步過來的資料夾會放在 " + state.AcceptRoot
	if free, err := app.DiskFree(state.AcceptRoot); err == nil {
		text += "，磁碟還剩 " + size(free)
	}
	if moving := state.Moving; moving != nil && moving.Error != "" {
		text += "\n" + moving.Error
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
		path, ok := win.PickFolder("選擇存放其他電腦同步過來的資料夾的位置")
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
					if !v.w.Message(product.Name, fmt.Sprintf("新位置的磁碟只剩 %s，放不下已經收到的資料夾（%s）。\n\n要只讓之後收到的資料夾放到新位置嗎？已經收到的會留在原處繼續同步。", size(free), size(need)), true) {
						return
					}
				} else {
					question := fmt.Sprintf("之後收到的資料夾會放在：\n%s\n\n已經收到的 %d 個資料夾要一起搬過去嗎？", path, len(received))
					if same {
						question += "\n（同一顆磁碟，搬移只要一下子。）"
					} else {
						question += fmt.Sprintf("\n需要 %s，新位置的磁碟還剩 %s；搬完後原本的磁碟會空出這些空間。搬移期間暫停同步。", size(need), size(free))
					}
					question += "\n\n選「是」一起搬；選「否」已經收到的留在原處繼續同步。"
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
