//go:build windows

package ui

import (
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"streaming-cdn-sync/internal/app"
	"streaming-cdn-sync/internal/engine"
	"streaming-cdn-sync/internal/lang"
	"streaming-cdn-sync/internal/netcheck"
	"streaming-cdn-sync/internal/room"
	"streaming-cdn-sync/internal/win"
)

type still struct{ state app.State }

func (s still) State() app.State { return s.state }
func (s still) Do(string, app.Request) (warning, err error) {
	return nil, errors.New("not in a test")
}

// outOfRoom is a new installation; inRoom one with everything going on at once.
func outOfRoom() app.State {
	return app.State{Version: "0.11.0", Device: "Laptop", AcceptRoot: `C:\Users\someone\FolderSync`, Update: app.UpdateStatus{State: "off"}, RelayLimit: 2 << 30}
}

func inRoom() app.State {
	now := time.Now()
	folder := func(id, name string) engine.FolderConfig {
		return engine.FolderConfig{ID: id, Name: name, Path: `C:\Users\someone\Documents\` + name}
	}
	file := app.ShareFile{FolderID: "a", Path: "Quarterly report/Budget 2027.xlsx"}
	state := app.State{
		Running: true, Room: "k7m2-pq9x-4rtz", Web: "https://streaming-cdn.example/foldersync#k7m2-pq9x-4rtz", Phone: "https://streaming-cdn.example/foldersync/app/k7m2pq9x4rtz",
		Version: "0.11.0", Device: "Laptop", AcceptRoot: `C:\Users\someone\FolderSync`,
		Update:    app.UpdateStatus{State: "failed", Error: "the website answered 503", Checked: now.UnixMilli()},
		RelayUsed: 600 << 20, RelayLimit: 2 << 30, RelayQuota: true, ErrorReports: true,
		Folders: []engine.FolderConfig{folder("a", "Projects"), folder("b", "Photos"), folder("c", "Music")},
		Shares: []app.ShareState{
			{Share: app.Share{ID: "1", Name: "Quarterly report", Access: "edit", Expires: now.Add(30 * 24 * time.Hour).UnixMilli(), Files: []app.ShareFile{file}},
				Link: "https://streaming-cdn.example/foldersync/s/abcdefghijkl", Missing: []string{file.Path}, Visitors: 3},
			{Share: app.Share{ID: "2", Name: "Holiday photos", Access: "read"}, Expired: true},
		},
		Storage: app.StorageView{Configured: true, Endpoint: "https://s3.eu-central-1.amazonaws.com", Bucket: "family-backup", Prefix: "foldersync", AccessKey: "AKIAEXAMPLE", Share: true},
		Sync: engine.Status{Pending: 1284, Devices: []engine.DeviceStatus{{Name: "Office PC"}, {Name: "Phone", Relayed: true}},
			Folders: []engine.FolderStatus{{ID: "a", Files: 12840, Pending: 1284}, {ID: "b", Files: 12, Incoming: 1200}, {ID: "c", Files: 3}},
			Cloud:   engine.CloudStatus{Enabled: true, Stored: 12840, Pending: 1284, Error: "storage answered 403 AccessDenied"}},
	}
	state.Network.Result = netcheck.Result{Kind: netcheck.Restricted, Checked: now.UnixMilli()}
	state.Network.Routes = &room.Routes{Site: room.RouteOK, RelayUDP: room.RouteQuota, RelayUDP443: room.RouteBlocked, RelayUDP53: room.RouteUnavailable, RelayTCP: room.RouteOK, RelayHTTP: room.RouteOK}
	state.Network.RoutesChecked = now.UnixMilli()
	return state
}

// Every page of the settings window in every language: no text is cut off,
// nothing covers anything else or runs out of the window. With
// FOLDERSYNC_SNAPSHOTS=<folder> each page is also saved as a picture.
func TestWindowFitsEveryLanguage(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer lang.Set("en")
	pictures := os.Getenv("FOLDERSYNC_SNAPSHOTS")
	for _, language := range lang.Names() {
		lang.Set(language)
		for scene, state := range map[string]app.State{"new": outOfRoom(), "room": inRoom()} {
			v, err := New(still{state}, win.AppIcon(false)).build()
			if err != nil {
				t.Skip("no windows here: ", err)
			}
			width, height := v.w.Size()
			v.lastWidth, v.lastHeight = width, height
			for tab := range v.sections {
				v.nav.SelectIndex(tab)
				v.refresh()
				where := language + "/" + scene + "/" + v.sections[tab]
				checkPage(t, where, v)
				if pictures != "" {
					save(t, filepath.Join(pictures, language+"-"+scene+"-"+string(rune('0'+tab))+".png"), v.w)
				}
			}
			v.w.Close()
		}
	}
}

func checkPage(t *testing.T, where string, v *window) {
	t.Helper()
	width, height := v.w.Size()
	type box struct {
		c          *win.Control
		x, y, w, h int
	}
	var boxes []box
	for _, c := range v.w.Controls() {
		x, y, w, h, shown := c.Bounds()
		if !shown {
			continue
		}
		name := c.Kind() + " " + c.Text()
		if !c.Fits() {
			t.Errorf("%s: cut off (%d×%d): %s", where, w, h, name)
		}
		if x < 0 || y < 0 || x+w > width+1 || y+h > height+1 {
			t.Errorf("%s: outside the window (%d,%d %d×%d in %d×%d): %s", where, x, y, w, h, width, height, name)
		}
		if c.Kind() == "list" && h < 58 {
			t.Errorf("%s: a list only %d high", where, h)
		}
		if c.Kind() != "group" && w > 0 && h > 0 {
			boxes = append(boxes, box{c, x, y, w, h})
		}
	}
	for i, a := range boxes {
		for _, b := range boxes[i+1:] {
			if a.x < b.x+b.w-1 && b.x < a.x+a.w-1 && a.y < b.y+b.h-1 && b.y < a.y+a.h-1 {
				t.Errorf("%s: %s %q covers %s %q", where, a.c.Kind(), a.c.Text(), b.c.Kind(), b.c.Text())
			}
		}
	}
}

func save(t *testing.T, path string, w *win.Window) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, w.Snapshot()); err != nil {
		t.Fatal(err)
	}
}
