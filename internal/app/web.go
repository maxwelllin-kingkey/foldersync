package app

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"streaming-cdn-sync/internal/bucket"
	"streaming-cdn-sync/internal/engine"
	"streaming-cdn-sync/internal/product"
	"streaming-cdn-sync/internal/report"
)

//go:embed settings.html
var settingsPage []byte

// Desktop is what the settings page needs from the Windows side.
type Desktop struct {
	// PickFolder shows the folder picker.
	PickFolder func(title string) (string, bool)
	// PickFiles shows the file picker (several files), starting in dir.
	PickFiles func(title, dir string) ([]string, bool)
	// Open opens a folder in File Explorer.
	Open func(path string)
	// Forget stops showing a folder's sync state (it no longer syncs).
	Forget func(folder engine.FolderConfig)
}

// Settings is the settings page: served on 127.0.0.1 only, under a secret
// path, and only to requests naming that address as their host (a web page
// elsewhere cannot reach it, even through a DNS name pointing here).
type Settings struct {
	runner   *Runner
	desktop  Desktop
	token    string
	listener net.Listener
	// CheckUpdate checks for a new version now (the background program sets it).
	CheckUpdate func() (warning, err error)
	// OnQuit ends the background program (the settings window asks, for an update or removal).
	OnQuit func()
}

// NewSettings is the settings actions without a page (the settings window uses them).
func NewSettings(runner *Runner, desktop Desktop) *Settings {
	return &Settings{runner: runner, desktop: desktop}
}

// Runner is the app's runner (its state for the settings window).
func (s *Settings) Runner() *Runner { return s.runner }

// StartSettings listens on a free local port.
func StartSettings(runner *Runner, desktop Desktop) (*Settings, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	settings := &Settings{runner: runner, desktop: desktop, token: randomText(24), listener: listener}
	go func() { _ = http.Serve(listener, settings) }()
	return settings, nil
}

// URL is the page's address (with its secret).
func (s *Settings) URL() string {
	return "http://" + s.listener.Addr().String() + "/s/" + s.token + "/"
}

func (s *Settings) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Host != s.listener.Addr().String() {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	prefix := "/s/" + s.token + "/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	route := strings.TrimPrefix(r.URL.Path, prefix)
	if route == "" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; img-src data:")
		_, _ = w.Write(settingsPage)
		return
	}
	if r.Method == http.MethodPost && route == "api/quit" && s.OnQuit != nil {
		w.WriteHeader(http.StatusNoContent)
		go s.OnQuit()
		return
	}
	if r.Method == http.MethodGet && route == "api/state" {
		s.writeState(w)
		return
	}
	if r.Method == http.MethodGet && route == "api/phone-qr" {
		s.writePhoneQR(w)
		return
	}
	if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	var body Request
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body)
	warning, err := s.Do(route, body)
	if errors.Is(err, errUnknownAction) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	state := s.stateBody()
	if warning != nil {
		state["warning"] = warning.Error()
	}
	_ = json.NewEncoder(w).Encode(state)
}

// Request is what an action takes (the settings page's JSON, the settings window's fields).
type Request struct {
	Room   string `json:"room"`
	Create bool   `json:"create"`
	Name   string `json:"name"`
	ID     string `json:"id"`
	Access string `json:"access"`
	// Days until a share link expires (0: never; -1: unchanged).
	Days     int    `json:"days"`
	FolderID string `json:"folderId"`
	Path     string `json:"path"`
	// Storage settings.
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region"`
	Bucket    string `json:"bucket"`
	Prefix    string `json:"prefix"`
	AccessKey string `json:"accessKey"`
	SecretKey string `json:"secretKey"`
	Share     *bool  `json:"share"`
	// Paths the settings window picked (its pickers run in the signed-in
	// session; the background program has no screen). Empty: pick here.
	Paths []string `json:"paths,omitempty"`
	// api/network/check: also try the site and each relay route.
	Full bool `json:"full,omitempty"`
	// api/accept-root: move the folders already received too.
	Move bool `json:"move,omitempty"`
	// api/error-reports: send what goes wrong (true) or not.
	On bool `json:"on,omitempty"`
}

var errUnknownAction = errors.New("unknown action")

// Do carries out one settings action ("api/room", "api/folders/add"…). A
// warning is a success with something to tell (storage web pages cannot use yet).
func (s *Settings) Do(action string, body Request) (warning, err error) {
	switch action {
	case "api/room":
		room := EnteredRoom(strings.ToLower(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(body.Room))), time.Now())
		if body.Create {
			room = NewRoomCode()
		}
		if !ValidRoom(room) {
			return nil, errors.New("房間代碼不正確，請確認每個字元都輸入正確")
		}
		return nil, s.runner.Change(func(c *Config) error { c.SwitchRoom(room); return nil })
	case "api/network/check":
		s.runner.CheckNetwork(body.Full)
		return nil, nil
	case "api/leave":
		return nil, s.runner.Change(func(c *Config) error { c.SwitchRoom(""); return nil })
	case "api/device":
		name := strings.TrimSpace(body.Name)
		if name == "" || len([]rune(name)) > 32 {
			return nil, errors.New("裝置名稱是 1–32 個字")
		}
		return nil, s.runner.Change(func(c *Config) error { c.DeviceName = name; return nil })
	case "api/folders/add":
		return nil, s.addFolder(body.Paths)
	case "api/accept-root":
		// The settings window picks the place itself; the settings page (Mac,
		// Linux) asks the background program to show its picker.
		if len(body.Paths) == 0 {
			if s.desktop.PickFolder == nil {
				return nil, errors.New("這台電腦無法選擇資料夾")
			}
			picked, ok := s.desktop.PickFolder("選擇收到的資料夾要放的位置")
			if !ok {
				return nil, nil
			}
			body.Paths = []string{picked}
		}
		if len(body.Paths) != 1 {
			return nil, errors.New("請選一個資料夾")
		}
		return nil, s.runner.SetAcceptRoot(body.Paths[0], body.Move, s.desktop.Forget)
	case "api/folders/remove":
		return nil, s.removeFolder(body.ID)
	case "api/folders/open":
		for _, folder := range s.runner.State().Folders {
			if folder.ID == body.ID && s.desktop.Open != nil {
				s.desktop.Open(folder.Path)
			}
		}
		return nil, nil
	case "api/storage/save":
		return s.saveStorage(body.Endpoint, body.Region, body.Bucket, body.Prefix, body.AccessKey, body.SecretKey, body.Share)
	case "api/storage/remove":
		return nil, s.runner.Change(func(c *Config) error {
			c.Storage = &Storage{Removed: true, Share: c.Storage == nil || c.Storage.Share, Updated: time.Now().UnixMilli()}
			return nil
		})
	case "api/shares/create":
		return nil, s.createShare(body.Paths)
	case "api/shares/add":
		return nil, s.addToShare(body.ID, body.Paths)
	case "api/error-reports":
		return nil, report.SetOff(s.runner.Dir(), !body.On)
	case "api/update/check":
		if s.CheckUpdate != nil {
			return s.CheckUpdate()
		}
		return nil, errors.New("這個版本不會自動更新")
	case "api/shares/update":
		return nil, s.updateShare(body.ID, body.Name, body.Access, body.Days)
	case "api/shares/remove-file":
		return nil, s.runner.ChangeShares(func(c *Config) error {
			share := c.share(body.ID)
			if share == nil {
				return errors.New("找不到這個分享連結")
			}
			kept := share.Files[:0]
			for _, file := range share.Files {
				if file.FolderID != body.FolderID || file.Path != body.Path {
					kept = append(kept, file)
				}
			}
			share.Files = kept
			return nil
		})
	case "api/shares/remove":
		return nil, s.runner.ChangeShares(func(c *Config) error {
			kept := c.Shares[:0]
			for _, share := range c.Shares {
				if share.ID != body.ID {
					kept = append(kept, share)
				}
			}
			c.Shares = kept
			return nil
		})
	}
	return nil, errUnknownAction
}

func (s *Settings) stateBody() map[string]any {
	config := s.runner.Config()
	return map[string]any{
		"product": product.Name, "state": s.runner.State(), "acceptRoot": config.AcceptRoot, "deviceName": config.DeviceName,
	}
}

func (s *Settings) writeState(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.stateBody())
}

// saveStorage checks new storage settings and keeps them; a blank secret
// keeps the one already saved. The warning says web pages cannot use
// storage yet (it refused to allow them).
func (s *Settings) saveStorage(endpoint, region, bucketName, prefix, accessKey, secretKey string, share *bool) (warning, err error) {
	config := s.runner.Config()
	if secretKey == "" && config.Storage != nil && config.Storage.AccessKey == strings.TrimSpace(accessKey) {
		if existing, ok := config.Storage.bucketConfig(); ok {
			secretKey = existing.SecretKey
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, corsErr, err := TestStorage(ctx, bucket.Config{Endpoint: endpoint, Region: region, Bucket: bucketName, Prefix: prefix, AccessKey: accessKey, SecretKey: secretKey}, webOrigins(config.Origin))
	if err != nil {
		return nil, errors.New("無法使用這個儲存空間：" + err.Error())
	}
	normalized := client.Config()
	protected, err := ProtectForMachine(normalized.SecretKey)
	if err != nil {
		return nil, err
	}
	shared := true
	if share != nil {
		shared = *share
	}
	err = s.runner.Change(func(c *Config) error {
		c.Storage = &Storage{Endpoint: normalized.Endpoint, Region: strings.TrimSpace(region), Bucket: normalized.Bucket, Prefix: normalized.Prefix,
			AccessKey: normalized.AccessKey, SecretProtected: protected, SecretMachine: true, Share: shared, Updated: time.Now().UnixMilli()}
		return nil
	})
	if err == nil && corsErr != nil {
		warning = errors.New("儲存空間可以使用，但它拒絕讓網頁版直接下載（CORS）。請在儲存空間的設定裡允許來源 " + strings.Join(webOrigins(config.Origin), ", ") + " 使用 GET、PUT、HEAD；設定前網頁版仍會用點對點傳輸。")
	}
	return warning, err
}

func (s *Settings) addFolder(paths []string) error {
	path := ""
	if len(paths) > 0 {
		path = paths[0]
	} else {
		if s.desktop.PickFolder == nil {
			return errors.New("這台電腦無法選擇資料夾")
		}
		picked, ok := s.desktop.PickFolder("選擇要同步的資料夾")
		if !ok {
			return nil
		}
		path = picked
	}
	path = filepath.Clean(path)
	if err := checkShareable(path); err != nil {
		return err
	}
	if err := folderConflict(path, s.runner.Config(), s.runner.State().Folders, s.runner.Dir()); err != nil {
		return err
	}
	return s.runner.Change(func(c *Config) error {
		c.Folders = append(c.Folders, engine.FolderConfig{ID: NewFolderID(), Name: filepath.Base(path), Path: path})
		return nil
	})
}

func (s *Settings) removeFolder(id string) error {
	var removed *engine.FolderConfig
	err := s.runner.Change(func(c *Config) error {
		kept := c.Folders[:0]
		for _, folder := range c.Folders {
			if folder.ID == id {
				copied := folder
				removed = &copied
				continue
			}
			kept = append(kept, folder)
		}
		c.Folders = kept
		return nil
	})
	if err == nil && removed != nil && s.desktop.Forget != nil {
		s.desktop.Forget(*removed)
	}
	return err
}

// checkShareable refuses a drive's root and the system's own folders.
func checkShareable(path string) error {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return errors.New("找不到這個資料夾")
	}
	real := realPath(path)
	if filepath.Dir(path) == path || filepath.Dir(real) == real {
		return errors.New("不能同步整個磁碟，請選一個資料夾")
	}
	for _, system := range systemFolders() {
		if system != "" && overlaps(system, path) {
			return errors.New("系統資料夾不能同步")
		}
	}
	if home, err := os.UserHomeDir(); err == nil && samePath(home, path) {
		return errors.New("不能同步整個使用者資料夾，請選裡面的一個資料夾")
	}
	return nil
}

// folderConflict refuses a folder that would sync into itself, or that
// another part of the app already writes to: one already syncing (or inside
// it, or holding it), where other computers' folders are kept (they would
// come back in again and again), another room's folder, or the app's data.
func folderConflict(path string, config Config, syncing []engine.FolderConfig, appDir string) error {
	for _, folder := range syncing {
		if overlaps(folder.Path, path) {
			return errors.New("這個資料夾和已經在同步的「" + folder.Name + "」重疊（同一個資料夾或在彼此裡面），會重複同步")
		}
	}
	for _, folder := range config.Folders {
		if overlaps(folder.Path, path) {
			return errors.New("這個資料夾和已經在同步的「" + folder.Name + "」重疊（同一個資料夾或在彼此裡面），會重複同步")
		}
	}
	if config.AcceptRoot != "" && overlaps(config.AcceptRoot, path) {
		return errors.New("其他電腦同步過來的資料夾放在「" + config.AcceptRoot + "」：不能選它、它裡面或它的上層資料夾，否則收到的檔案會再被同步出去，一直循環")
	}
	for room, folders := range config.RoomFolders {
		if room == config.Room {
			continue
		}
		for _, folder := range folders {
			if overlaps(folder.Path, path) {
				return errors.New("這個資料夾和另一個房間（" + room + "）的同步資料夾「" + folder.Name + "」重疊，請選另一個資料夾")
			}
		}
	}
	if appDir != "" && overlaps(appDir, path) {
		return errors.New("這是 App 自己的資料夾，不能同步")
	}
	return nil
}

// overlaps: one path is the other or inside it, by where they really are
// (realPath: drive aliases, links and short names resolved).
func overlaps(a, b string) bool {
	return within(a, b) || within(b, a)
}

// within: inner is outer or inside it, by name or by where it really is.
func within(outer, inner string) bool {
	for _, pair := range [][2]string{{outer, inner}, {realPath(outer), realPath(inner)}} {
		o, i := strings.ToLower(filepath.Clean(pair[0])), strings.ToLower(filepath.Clean(pair[1]))
		if o == i || strings.HasPrefix(i, strings.TrimSuffix(o, string(filepath.Separator))+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b)) || strings.EqualFold(realPath(a), realPath(b))
}

// writePhoneQR answers the room's QR code for a phone (the settings page
// shows it as an image; the page may only show data: images).
func (s *Settings) writePhoneQR(w http.ResponseWriter) {
	state := s.runner.State()
	body := map[string]string{"link": state.Phone}
	if state.Phone != "" {
		image, err := QRCodeDataURL(state.Phone, 6)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		body["image"] = image
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}
