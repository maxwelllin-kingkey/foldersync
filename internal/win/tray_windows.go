//go:build windows

// Package win is the app's Windows surface, in plain Win32 calls: the
// notification-area (tray) icon and its menu, the folder picker, the
// per-user install, and the single-instance guard.
package win

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32                = windows.NewLazySystemDLL("user32.dll")
	shell32               = windows.NewLazySystemDLL("shell32.dll")
	kernel32              = windows.NewLazySystemDLL("kernel32.dll")
	procRegisterClassEx   = user32.NewProc("RegisterClassExW")
	procCreateWindowEx    = user32.NewProc("CreateWindowExW")
	procDefWindowProc     = user32.NewProc("DefWindowProcW")
	procDestroyWindow     = user32.NewProc("DestroyWindow")
	procGetMessage        = user32.NewProc("GetMessageW")
	procTranslateMessage  = user32.NewProc("TranslateMessage")
	procDispatchMessage   = user32.NewProc("DispatchMessageW")
	procPostQuitMessage   = user32.NewProc("PostQuitMessage")
	procPostMessage       = user32.NewProc("PostMessageW")
	procCreatePopupMenu   = user32.NewProc("CreatePopupMenu")
	procAppendMenu        = user32.NewProc("AppendMenuW")
	procTrackPopupMenu    = user32.NewProc("TrackPopupMenu")
	procDestroyMenu       = user32.NewProc("DestroyMenu")
	procSetForeground     = user32.NewProc("SetForegroundWindow")
	procGetCursorPos      = user32.NewProc("GetCursorPos")
	procRegisterWindowMsg = user32.NewProc("RegisterWindowMessageW")
	procCreateIconFromRes = user32.NewProc("CreateIconFromResourceEx")
	procMessageBox        = user32.NewProc("MessageBoxW")
	procShellNotifyIcon   = shell32.NewProc("Shell_NotifyIconW")
	procGetModuleHandle   = kernel32.NewProc("GetModuleHandleW")
)

const (
	wmDestroy      = 0x0002
	wmClose        = 0x0010
	wmCommand      = 0x0111
	wmUser         = 0x0400
	wmLButtonUp    = 0x0202
	wmLButtonDbl   = 0x0203
	wmRButtonUp    = 0x0205
	wmTrayCallback = wmUser + 1
	wmTrayUpdate   = wmUser + 2
	wmTrayRun      = wmUser + 3

	nimAdd     = 0
	nimModify  = 1
	nimDelete  = 2
	nifMessage = 0x1
	nifIcon    = 0x2
	nifTip     = 0x4
	nifInfo    = 0x10

	mfString       = 0x0
	mfPopup        = 0x10
	mfGrayed       = 0x1
	mfSeparator    = 0x800
	tpmReturnCmd   = 0x0100
	tpmRightButton = 0x0002
)

type notifyIconData struct {
	CbSize           uint32
	HWnd             windows.Handle
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            windows.Handle
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         windows.GUID
	HBalloonIcon     windows.Handle
}

type wndClassEx struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     windows.Handle
	HIcon         windows.Handle
	HCursor       windows.Handle
	HbrBackground windows.Handle
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       windows.Handle
}

type msg struct {
	HWnd    windows.Handle
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
}

// MenuItem is one line of the tray menu; one with Items opens a submenu.
type MenuItem struct {
	Title     string
	Disabled  bool
	Separator bool
	Action    func()
	Items     []MenuItem
	// ShowBar draws a bar under the title, filled to Bar (0–1); such an item is information only.
	ShowBar bool
	Bar     float64
}

// Tray is the notification-area icon.
type Tray struct {
	// Icon is the icon's image, in .ico format.
	Icon []byte
	// Menu builds the menu each time it opens (so it shows the state now).
	Menu func() []MenuItem
	// OnOpen runs on a left click.
	OnOpen func()

	mu       sync.Mutex
	hwnd     windows.Handle
	tip      string
	info     [2]string
	actions  map[uint32]func()
	created  uint32
	iconHand windows.Handle
	runQueue []func()
	// bars: the items with a bar in the menu being shown (the tray's thread only).
	bars []MenuItem
}

// OnUI runs fn on the tray's thread, the one windows are made on (from any goroutine).
func (t *Tray) OnUI(fn func()) {
	t.mu.Lock()
	t.runQueue = append(t.runQueue, fn)
	hwnd := t.hwnd
	t.mu.Unlock()
	if hwnd != 0 {
		procPostMessage.Call(uintptr(hwnd), wmTrayRun, 0, 0)
	}
}

var (
	trayMu      sync.Mutex
	trayForProc *Tray
	wndProcOnce sync.Once
	wndProcPtr  uintptr
)

// Run shows the icon and handles it until ctx ends or Quit is called. It
// owns its OS thread: Win32 windows belong to the thread that made them.
func (t *Tray) Run(ctx context.Context) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	trayMu.Lock()
	trayForProc = t
	trayMu.Unlock()
	wndProcOnce.Do(func() { wndProcPtr = syscall.NewCallback(windowProc) })

	instance, _, _ := procGetModuleHandle.Call(0)
	className, _ := windows.UTF16PtrFromString("FolderSyncTray")
	class := wndClassEx{LpfnWndProc: wndProcPtr, HInstance: windows.Handle(instance), LpszClassName: className}
	class.CbSize = uint32(unsafe.Sizeof(class))
	procRegisterClassEx.Call(uintptr(unsafe.Pointer(&class)))
	hwnd, _, err := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(className)), 0, 0, 0, 0, 0, 0, 0, instance, 0)
	if hwnd == 0 {
		return err
	}
	taskbarCreated, _ := windows.UTF16PtrFromString("TaskbarCreated")
	created, _, _ := procRegisterWindowMsg.Call(uintptr(unsafe.Pointer(taskbarCreated)))
	t.mu.Lock()
	t.hwnd = windows.Handle(hwnd)
	t.created = uint32(created)
	t.iconHand = iconHandle(t.Icon)
	t.mu.Unlock()
	if !t.notify(nimAdd) {
		return errors.New("tray: the notification area refused the icon")
	}
	// Work asked for before the window existed.
	procPostMessage.Call(hwnd, wmTrayRun, 0, 0)
	go func() {
		<-ctx.Done()
		procPostMessage.Call(hwnd, wmClose, 0, 0)
	}()
	var message msg
	for {
		result, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		if int32(result) <= 0 {
			break
		}
		if dialogMessage(&message) {
			continue
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&message)))
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&message)))
	}
	t.notify(nimDelete)
	return nil
}

// Quit closes the icon; Run returns.
func (t *Tray) Quit() {
	t.mu.Lock()
	hwnd := t.hwnd
	t.mu.Unlock()
	if hwnd != 0 {
		procPostMessage.Call(uintptr(hwnd), wmClose, 0, 0)
	}
}

// SetTooltip changes the text shown when the pointer rests on the icon.
func (t *Tray) SetTooltip(text string) {
	t.mu.Lock()
	changed := t.tip != text
	t.tip = text
	hwnd := t.hwnd
	t.mu.Unlock()
	if changed && hwnd != 0 {
		procPostMessage.Call(uintptr(hwnd), wmTrayUpdate, 0, 0)
	}
}

// Notify shows a notification beside the icon.
func (t *Tray) Notify(title, text string) {
	t.mu.Lock()
	t.info = [2]string{title, text}
	hwnd := t.hwnd
	t.mu.Unlock()
	if hwnd != 0 {
		procPostMessage.Call(uintptr(hwnd), wmTrayUpdate, 1, 0)
	}
}

func copyUTF16(dst []uint16, text string) {
	encoded, _ := windows.UTF16FromString(text)
	if len(encoded) > len(dst) {
		encoded = encoded[:len(dst)]
		encoded[len(dst)-1] = 0
	}
	copy(dst, encoded)
}

func (t *Tray) notify(action uintptr) bool {
	t.mu.Lock()
	data := notifyIconData{HWnd: t.hwnd, UID: 1, UFlags: nifMessage | nifIcon | nifTip, UCallbackMessage: wmTrayCallback, HIcon: t.iconHand}
	copyUTF16(data.SzTip[:], t.tip)
	if t.info[0] != "" && action == nimModify {
		data.UFlags |= nifInfo
		copyUTF16(data.SzInfoTitle[:], t.info[0])
		copyUTF16(data.SzInfo[:], t.info[1])
		t.info = [2]string{}
	}
	t.mu.Unlock()
	data.CbSize = uint32(unsafe.Sizeof(data))
	result, _, _ := procShellNotifyIcon.Call(action, uintptr(unsafe.Pointer(&data)))
	return result != 0
}

func (t *Tray) showMenu() {
	items := []MenuItem{}
	if t.Menu != nil {
		items = t.Menu()
	}
	actions := map[uint32]func(){}
	next := uint32(0)
	t.bars = nil
	var build func(items []MenuItem) uintptr
	build = func(items []MenuItem) uintptr {
		menu, _, _ := procCreatePopupMenu.Call()
		for _, item := range items {
			title, _ := windows.UTF16PtrFromString(item.Title)
			switch {
			case item.Separator:
				procAppendMenu.Call(menu, mfSeparator, 0, 0)
			case item.ShowBar:
				// Drawn by the tray (WM_MEASUREITEM / WM_DRAWITEM); the item data says which.
				next++
				t.bars = append(t.bars, item)
				procAppendMenu.Call(menu, mfOwnerDraw|mfGrayed, uintptr(next), uintptr(len(t.bars)))
			case len(item.Items) > 0:
				// The submenu is destroyed with the menu that holds it.
				procAppendMenu.Call(menu, mfString|mfPopup, build(item.Items), uintptr(unsafe.Pointer(title)))
			default:
				next++
				flags := uintptr(mfString)
				if item.Disabled || item.Action == nil {
					flags |= mfGrayed
				}
				procAppendMenu.Call(menu, flags, uintptr(next), uintptr(unsafe.Pointer(title)))
				actions[next] = item.Action
			}
		}
		return menu
	}
	menu := build(items)
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)
	t.mu.Lock()
	hwnd := t.hwnd
	t.mu.Unlock()
	var point struct{ X, Y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&point)))
	// The menu closes when clicked elsewhere only if the window is in front.
	procSetForeground.Call(uintptr(hwnd))
	chosen, _, _ := procTrackPopupMenu.Call(menu, tpmReturnCmd|tpmRightButton, uintptr(point.X), uintptr(point.Y), 0, uintptr(hwnd), 0)
	if action := actions[uint32(chosen)]; action != nil {
		go action()
	}
}

func windowProc(hwnd, message, wParam, lParam uintptr) uintptr {
	trayMu.Lock()
	t := trayForProc
	trayMu.Unlock()
	if t != nil {
		switch uint32(message) {
		case wmTrayCallback:
			switch uint32(lParam) & 0xffff {
			case wmRButtonUp:
				t.showMenu()
			case wmLButtonUp, wmLButtonDbl:
				if t.OnOpen != nil {
					go t.OnOpen()
				}
			}
			return 0
		case wmTrayUpdate:
			t.notify(nimModify)
			return 0
		case wmMeasureItem:
			if t.measureBar(lParam) {
				return 1
			}
		case wmDrawItem:
			if t.drawBar(lParam) {
				return 1
			}
		case wmTrayRun:
			t.mu.Lock()
			queue := t.runQueue
			t.runQueue = nil
			t.mu.Unlock()
			for _, fn := range queue {
				fn()
			}
			return 0
		case wmClose:
			procDestroyWindow.Call(hwnd)
			return 0
		case wmDestroy:
			procPostQuitMessage.Call(0)
			return 0
		}
		t.mu.Lock()
		created := t.created
		t.mu.Unlock()
		if created != 0 && uint32(message) == created {
			// Explorer restarted: the notification area is new, add the icon again.
			t.notify(nimAdd)
			return 0
		}
	}
	result, _, _ := procDefWindowProc.Call(hwnd, message, wParam, lParam)
	return result
}

// iconHandle loads an .ico image (its first entry) into an icon handle.
func iconHandle(ico []byte) windows.Handle {
	if len(ico) < 22 {
		return 0
	}
	size := uint32(ico[14]) | uint32(ico[15])<<8 | uint32(ico[16])<<16 | uint32(ico[17])<<24
	offset := uint32(ico[18]) | uint32(ico[19])<<8 | uint32(ico[20])<<16 | uint32(ico[21])<<24
	if int(offset+size) > len(ico) {
		return 0
	}
	width, height := int(ico[6]), int(ico[7])
	if width == 0 {
		width = 256
	}
	if height == 0 {
		height = 256
	}
	handle, _, _ := procCreateIconFromRes.Call(uintptr(unsafe.Pointer(&ico[offset])), uintptr(size), 1, 0x00030000, uintptr(width), uintptr(height), 0)
	return windows.Handle(handle)
}

// Ask shows a yes/no question (before any window exists); true for yes.
func Ask(title, text string) bool {
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(text)
	result, _, _ := procMessageBox.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0x4|0x20)
	return result == 6
}

// Message shows a plain message box (errors at start, before the tray exists).
func Message(title, text string) {
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(text)
	procMessageBox.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0x40)
}
