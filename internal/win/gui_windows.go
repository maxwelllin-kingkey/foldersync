//go:build windows

package win

import (
	"errors"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"streaming-cdn-sync/internal/lang"
)

// A small kit of Windows' own controls (plain Win32, common controls 6 as
// the app's manifest asks), enough for a settings window: tabs, labels,
// text boxes, buttons, check boxes, drop-down lists and list views, in the
// system's font and scaled for the screen's DPI. Everything runs on the
// thread of the tray's message loop.

var (
	gdi32                  = windows.NewLazySystemDLL("gdi32.dll")
	uxtheme                = windows.NewLazySystemDLL("uxtheme.dll")
	procSendMessage        = user32.NewProc("SendMessageW")
	procShowWindow         = user32.NewProc("ShowWindow")
	procSetWindowPos       = user32.NewProc("SetWindowPos")
	procMoveWindow         = user32.NewProc("MoveWindow")
	procGetClientRect      = user32.NewProc("GetClientRect")
	procGetWindowText      = user32.NewProc("GetWindowTextW")
	procGetWindowTextLen   = user32.NewProc("GetWindowTextLengthW")
	procSetWindowText      = user32.NewProc("SetWindowTextW")
	procEnableWindow       = user32.NewProc("EnableWindow")
	procGetFocus           = user32.NewProc("GetFocus")
	procSetTimer           = user32.NewProc("SetTimer")
	procGetDpiForWindow    = user32.NewProc("GetDpiForWindow")
	procGetSystemMetrics   = user32.NewProc("GetSystemMetrics")
	procIsDialogMessage    = user32.NewProc("IsDialogMessageW")
	procIsIconic           = user32.NewProc("IsIconic")
	procGetSysColorBrush   = user32.NewProc("GetSysColorBrush")
	procGetSysColor        = user32.NewProc("GetSysColor")
	procLoadCursor         = user32.NewProc("LoadCursorW")
	procOpenClipboard      = user32.NewProc("OpenClipboard")
	procCloseClipboard     = user32.NewProc("CloseClipboard")
	procEmptyClipboard     = user32.NewProc("EmptyClipboard")
	procSetClipboardData   = user32.NewProc("SetClipboardData")
	procSendIconMessage    = user32.NewProc("SendMessageW")
	procCreateFont         = gdi32.NewProc("CreateFontW")
	procDeleteObject       = gdi32.NewProc("DeleteObject")
	procSetBkColor         = gdi32.NewProc("SetBkColor")
	procSetWindowTheme     = uxtheme.NewProc("SetWindowTheme")
	procGlobalAlloc        = kernel32.NewProc("GlobalAlloc")
	procGlobalLock         = kernel32.NewProc("GlobalLock")
	procGlobalUnlock       = kernel32.NewProc("GlobalUnlock")
	procMulDiv             = kernel32.NewProc("MulDiv")
)

const (
	wsChild        = 0x40000000
	wsVisible      = 0x10000000
	wsTabStop      = 0x00010000
	wsGroup        = 0x00020000
	wsVScroll      = 0x00200000
	wsClipChildren = 0x02000000
	wsClipSiblings = 0x04000000
	wsOverlappedWindow = 0x00CF0000
	wsExClientEdge = 0x00000200
	wsExControlParent = 0x00010000

	wmSize           = 0x0005
	wmSetFont        = 0x0030
	wmSetIcon        = 0x0080
	wmNotify         = 0x004E
	wmGetMinMaxInfo  = 0x0024
	wmTimer          = 0x0113
	wmCtlColorStatic = 0x0138
	wmCtlColorBtn    = 0x0135
	wmDpiChanged     = 0x02E0
	wmApp            = 0x8000

	bsDefPushButton = 0x1
	bsAutoCheckBox  = 0x3
	bsGroupBox      = 0x7
	bsMultiline     = 0x2000
	bsTop           = 0x400
	bmGetCheck      = 0x00F0
	bmSetCheck      = 0x00F1
	esAutoHScroll   = 0x0080
	esPassword      = 0x0020
	esReadOnly      = 0x0800
	ssNoPrefix      = 0x0080
	ssEndEllipsis   = 0x4000
	cbsDropDownList = 0x0003
	cbAddString     = 0x0143
	cbResetContent  = 0x014B
	cbSetCurSel     = 0x014E
	cbGetCurSel     = 0x0147
	cbnSelChange    = 1
	bnClicked       = 0

	lvsReport       = 0x0001
	lvsSingleSel    = 0x0004
	lvsShowSelAlways = 0x0008
	lvsNoSortHeader = 0x8000
	lvmSetExStyle   = 0x1036
	lvmInsertColumn = 0x1061
	lvmSetColWidth  = 0x101E
	lvmInsertItem   = 0x104D
	lvmSetItemText  = 0x1074
	lvmDeleteAll    = 0x1009
	lvmGetNextItem  = 0x100C
	lvmSetItemState = 0x102B
	lvsExFullRow    = 0x0020
	lvsExDoubleBuf  = 0x00010000
	lvnItemChanged  = -101
	nmDblClk        = -3

	tcmInsertItem = 0x133E
	tcmGetCurSel  = 0x130B
	tcmAdjustRect = 0x1328
	tcnSelChange  = -551

	colorWindow = 5
	swShow      = 5
	swRestore   = 9
	swHide      = 0
)

type rect struct{ Left, Top, Right, Bottom int32 }

type nmhdr struct {
	HwndFrom uintptr
	IDFrom   uintptr
	Code     int32
}

type lvColumn struct {
	Mask       uint32
	Fmt        int32
	Cx         int32
	PszText    *uint16
	CchTextMax int32
	ISubItem   int32
	IImage     int32
	IOrder     int32
	CxMin      int32
	CxDefault  int32
	CxIdeal    int32
}

type lvItem struct {
	Mask       uint32
	IItem      int32
	ISubItem   int32
	State      uint32
	StateMask  uint32
	PszText    *uint16
	CchTextMax int32
	IImage     int32
	LParam     uintptr
	IIndent    int32
	IGroupID   int32
	CColumns   uint32
	PuColumns  uintptr
	PiColFmt   uintptr
	IGroup     int32
}

type tcItem struct {
	Mask        uint32
	DwState     uint32
	DwStateMask uint32
	PszText     *uint16
	CchTextMax  int32
	IImage      int32
	LParam      uintptr
}

// pointer turns an address Windows handed over (a message's lParam, locked
// memory) into a pointer; it does not point into Go's heap.
func pointer(address uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&address)) }

func send(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	result, _, _ := procSendMessage.Call(hwnd, uintptr(message), wParam, lParam)
	return result
}

// Window is a top-level window holding controls.
type Window struct {
	hwnd     uintptr
	dpi      int
	fonts    [3]uintptr // normal, heading, large
	nextID   uint16
	controls map[uint16]*Control
	byHandle map[uintptr]*Control
	minW     int
	minH     int

	// OnSize lays the controls out (sizes in 96-DPI units); OnTimer runs every tick;
	// OnClose says whether the window may close.
	OnSize  func(width, height int)
	OnTimer func()
	OnClose func()

	postMu sync.Mutex
	posted []func()
}

// Control is one child control.
type Control struct {
	w      *Window
	hwnd   uintptr
	id     uint16
	kind   string
	font   int
	// OnClick (buttons, check boxes), OnChange (drop-down lists, tabs,
	// list selection), OnDouble (list double click).
	OnClick  func()
	OnChange func()
	OnDouble func()
	// list views
	weights []int
	columns []string
	keys    []string
	rowsSig string
}

var (
	windowsMu    sync.Mutex
	windowsByH   = map[uintptr]*Window{}
	guiClassOnce sync.Once
	guiProcPtr   uintptr
	dialogWindow uintptr // the window keyboard navigation goes to (IsDialogMessage)
)

const guiClass = "FolderSyncWindow"

// NewWindow makes a window (hidden until Show); width and height are in 96-DPI units.
func NewWindow(title string, width, height int, icon []byte) (*Window, error) {
	guiClassOnce.Do(func() {
		guiProcPtr = syscall.NewCallback(guiProc)
		instance, _, _ := procGetModuleHandle.Call(0)
		className, _ := windows.UTF16PtrFromString(guiClass)
		brush, _, _ := procGetSysColorBrush.Call(colorWindow)
		cursor, _, _ := procLoadCursor.Call(0, 32512) // IDC_ARROW
		class := wndClassEx{LpfnWndProc: guiProcPtr, HInstance: windows.Handle(instance), LpszClassName: className,
			HbrBackground: windows.Handle(brush), HCursor: windows.Handle(cursor)}
		class.CbSize = uint32(unsafe.Sizeof(class))
		procRegisterClassEx.Call(uintptr(unsafe.Pointer(&class)))
	})
	w := &Window{controls: map[uint16]*Control{}, byHandle: map[uintptr]*Control{}, nextID: 100, minW: width * 3 / 4, minH: height * 3 / 4}
	instance, _, _ := procGetModuleHandle.Call(0)
	className, _ := windows.UTF16PtrFromString(guiClass)
	text, _ := windows.UTF16PtrFromString(title)
	const cwUseDefault = 0x80000000
	hwnd, _, err := procCreateWindowEx.Call(wsExControlParent, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(text)),
		wsOverlappedWindow|wsClipChildren, cwUseDefault, cwUseDefault, uintptr(width), uintptr(height), 0, 0, instance, 0)
	if hwnd == 0 {
		return nil, err
	}
	w.hwnd = hwnd
	windowsMu.Lock()
	windowsByH[hwnd] = w
	windowsMu.Unlock()
	w.dpi = 96
	if procGetDpiForWindow.Find() == nil {
		if dpi, _, _ := procGetDpiForWindow.Call(hwnd); dpi > 0 {
			w.dpi = int(dpi)
		}
	}
	w.makeFonts()
	if handle := iconHandle(icon); handle != 0 {
		send(hwnd, wmSetIcon, 0, uintptr(handle))
		send(hwnd, wmSetIcon, 1, uintptr(handle))
	}
	// Centred on the screen, at its scaled size.
	sw, _, _ := procGetSystemMetrics.Call(0)
	sh, _, _ := procGetSystemMetrics.Call(1)
	pw, ph := w.px(width), w.px(height)
	procSetWindowPos.Call(hwnd, 0, uintptr(max(0, (int(sw)-pw)/2)), uintptr(max(0, (int(sh)-ph)/2)), uintptr(pw), uintptr(ph), 0x0004 /* SWP_NOZORDER */)
	return w, nil
}

// Handle is the window's handle (as a dialog owner).
func (w *Window) Handle() uintptr { return w.hwnd }

func (w *Window) px(units int) int { return units * w.dpi / 96 }

func (w *Window) units(pixels int) int { return pixels * 96 / w.dpi }

func (w *Window) makeFonts() {
	for _, font := range w.fonts {
		if font != 0 {
			procDeleteObject.Call(font)
		}
	}
	// Han characters look different in each of these languages: name the
	// font instead of leaving the choice to the system's region.
	name := "Segoe UI"
	switch lang.Current().Name {
	case "ja":
		name = "Yu Gothic UI"
	case "ko":
		name = "Malgun Gothic"
	case "zh-Hans":
		name = "Microsoft YaHei UI"
	}
	face, _ := windows.UTF16PtrFromString(name)
	make := func(points, weight int) uintptr {
		height, _, _ := procMulDiv.Call(uintptr(points*10), uintptr(w.dpi), 720)
		font, _, _ := procCreateFont.Call(uintptr(-int32(height)), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
		return font
	}
	w.fonts = [3]uintptr{make(9, 400), make(11, 600), make(20, 600)}
}

// Show brings the window up, in front.
func (w *Window) Show() {
	if minimized, _, _ := procIsIconic.Call(w.hwnd); minimized != 0 {
		procShowWindow.Call(w.hwnd, swRestore)
	} else {
		procShowWindow.Call(w.hwnd, swShow)
	}
	procSetForeground.Call(w.hwnd)
	dialogWindow = w.hwnd
	w.layout()
}

// Close destroys the window.
func (w *Window) Close() { procDestroyWindow.Call(w.hwnd) }

// StartTimer calls OnTimer every interval (milliseconds).
func (w *Window) StartTimer(milliseconds int) { procSetTimer.Call(w.hwnd, 1, uintptr(milliseconds), 0) }

// Post runs fn on the window's thread (from any goroutine).
func (w *Window) Post(fn func()) {
	w.postMu.Lock()
	w.posted = append(w.posted, fn)
	w.postMu.Unlock()
	procPostMessage.Call(w.hwnd, wmApp, 0, 0)
}

func (w *Window) layout() {
	if w.OnSize == nil {
		return
	}
	var client rect
	procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&client)))
	w.OnSize(w.units(int(client.Right)), w.units(int(client.Bottom)))
}

// Message shows a message box owned by the window; yesNo asks, and says whether the answer was yes.
func (w *Window) Message(title, text string, yesNo bool) bool {
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(text)
	flags := uintptr(0x40) // information
	if yesNo {
		flags = 0x4 | 0x20 // yes/no, question
	}
	result, _, _ := procMessageBox.Call(w.hwnd, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), flags)
	return result == 6
}

// Warn shows an error message owned by the window.
func (w *Window) Warn(title, text string) {
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(text)
	procMessageBox.Call(w.hwnd, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0x30)
}

func (w *Window) add(class, text string, style, exStyle uint32, kind string, font int) *Control {
	w.nextID++
	id := w.nextID
	className, _ := windows.UTF16PtrFromString(class)
	caption, _ := windows.UTF16PtrFromString(text)
	instance, _, _ := procGetModuleHandle.Call(0)
	hwnd, _, _ := procCreateWindowEx.Call(uintptr(exStyle), uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(caption)),
		uintptr(wsChild|wsVisible|style), 0, 0, 10, 10, w.hwnd, uintptr(id), instance, 0)
	c := &Control{w: w, hwnd: hwnd, id: id, kind: kind, font: font}
	send(hwnd, wmSetFont, w.fonts[font], 1)
	w.controls[id] = c
	w.byHandle[hwnd] = c
	return c
}

// Label is static text (it wraps when given more than one line of height).
func (w *Window) Label(text string) *Control {
	return w.add("STATIC", text, ssNoPrefix, 0, "label", 0)
}

// Heading is a label in the larger, semibold font; Large is bigger still.
func (w *Window) Heading(text string) *Control { return w.add("STATIC", text, ssNoPrefix, 0, "label", 1) }
func (w *Window) Large(text string) *Control   { return w.add("STATIC", text, ssNoPrefix, 0, "label", 2) }

// Button is a push button; Default is the one Enter presses.
func (w *Window) Button(text string, onClick func()) *Control {
	c := w.add("BUTTON", text, wsTabStop, 0, "button", 0)
	c.OnClick = onClick
	return c
}

// Check is a check box.
func (w *Window) Check(text string) *Control {
	return w.add("BUTTON", text, wsTabStop|bsAutoCheckBox|bsMultiline|bsTop, 0, "check", 0)
}

// Group is a group box (a frame with a title).
func (w *Window) Group(text string) *Control {
	return w.add("BUTTON", text, bsGroupBox, 0, "group", 0)
}

// Edit is a one-line text box.
func (w *Window) Edit(password, readOnly bool) *Control {
	style := uint32(wsTabStop | esAutoHScroll)
	if password {
		style |= esPassword
	}
	if readOnly {
		style |= esReadOnly
	}
	return w.add("EDIT", "", style, wsExClientEdge, "edit", 0)
}

// Combo is a drop-down list.
func (w *Window) Combo(items []string) *Control {
	c := w.add("COMBOBOX", "", wsTabStop|wsVScroll|cbsDropDownList, 0, "combo", 0)
	c.SetItems(items)
	return c
}

// Tabs is a tab control (the pages' controls are laid over it).
func (w *Window) Tabs(names []string) *Control {
	c := w.add("SysTabControl32", "", wsTabStop|wsClipSiblings, 0, "tabs", 0)
	for index, name := range names {
		text, _ := windows.UTF16PtrFromString(name)
		item := tcItem{Mask: 1 /* TCIF_TEXT */, PszText: text}
		send(c.hwnd, tcmInsertItem, uintptr(index), uintptr(unsafe.Pointer(&item)))
	}
	return c
}

// List is a list view with columns; weights share its width among them.
func (w *Window) List(columns []string, weights []int) *Control {
	c := w.add("SysListView32", "", wsTabStop|lvsReport|lvsSingleSel|lvsShowSelAlways|lvsNoSortHeader, wsExClientEdge, "list", 0)
	send(c.hwnd, lvmSetExStyle, lvsExFullRow|lvsExDoubleBuf, lvsExFullRow|lvsExDoubleBuf)
	explorer, _ := windows.UTF16PtrFromString("Explorer")
	procSetWindowTheme.Call(c.hwnd, uintptr(unsafe.Pointer(explorer)), 0)
	for index, name := range columns {
		text, _ := windows.UTF16PtrFromString(name)
		column := lvColumn{Mask: 0x1 | 0x2 | 0x4 | 0x8, Cx: 100, PszText: text, ISubItem: int32(index)}
		send(c.hwnd, lvmInsertColumn, uintptr(index), uintptr(unsafe.Pointer(&column)))
	}
	c.weights, c.columns = weights, columns
	return c
}

var (
	comctl32             = windows.NewLazySystemDLL("comctl32.dll")
	procImageListCreate  = comctl32.NewProc("ImageList_Create")
)

// Nav is a navigation list (the left column of a settings window): one
// item per section, tall rows, the system's selection highlight.
func (w *Window) Nav(items []string) *Control {
	const lvsNoColumnHeader = 0x4000
	c := w.add("SysListView32", "", wsTabStop|lvsReport|lvsSingleSel|lvsShowSelAlways|lvsNoColumnHeader, 0, "nav", 1)
	send(c.hwnd, lvmSetExStyle, lvsExFullRow|lvsExDoubleBuf, lvsExFullRow|lvsExDoubleBuf)
	explorer, _ := windows.UTF16PtrFromString("Explorer")
	procSetWindowTheme.Call(c.hwnd, uintptr(unsafe.Pointer(explorer)), 0)
	const sidebar = 0x00F3F3F3 // the light grey of a settings sidebar (0x00BBGGRR)
	send(c.hwnd, 0x1001 /* LVM_SETBKCOLOR */, 0, sidebar)
	send(c.hwnd, 0x1026 /* LVM_SETTEXTBKCOLOR */, 0, sidebar)
	// Taller rows: a small-image list as tall as a row should be.
	images, _, _ := procImageListCreate.Call(1, uintptr(w.px(34)), 0x20 /* ILC_COLOR32 */, 1, 0)
	send(c.hwnd, 0x1003 /* LVM_SETIMAGELIST */, 1 /* LVSIL_SMALL */, images)
	text, _ := windows.UTF16PtrFromString("")
	column := lvColumn{Mask: 0x2 | 0x4, Cx: 100, PszText: text}
	send(c.hwnd, lvmInsertColumn, 0, uintptr(unsafe.Pointer(&column)))
	c.weights = []int{1}
	keys := make([]string, len(items))
	rows := make([][]string, len(items))
	for index, item := range items {
		keys[index], rows[index] = item, []string{"  " + item}
	}
	c.SetRows(keys, rows)
	c.SelectIndex(0)
	return c
}

// SelectIndex selects a row of a list (or nav).
func (c *Control) SelectIndex(index int) {
	clear := lvItem{State: 0, StateMask: 0x3}
	send(c.hwnd, lvmSetItemState, ^uintptr(0), uintptr(unsafe.Pointer(&clear)))
	state := lvItem{State: 0x3, StateMask: 0x3}
	send(c.hwnd, lvmSetItemState, uintptr(index), uintptr(unsafe.Pointer(&state)))
}

// SelectedIndex is the selected row (-1 for none).
func (c *Control) SelectedIndex() int {
	return int(int32(send(c.hwnd, lvmGetNextItem, ^uintptr(0), 0x2)))
}

// Move places the control (96-DPI units, in the window's client area).
func (c *Control) Move(x, y, width, height int) {
	w := c.w
	if c.kind == "combo" {
		height = 240 // the list that drops down
	}
	procMoveWindow.Call(c.hwnd, uintptr(w.px(x)), uintptr(w.px(y)), uintptr(w.px(width)), uintptr(w.px(height)), 1)
	if (c.kind == "list" || c.kind == "nav") && len(c.weights) > 0 {
		total := 0
		for _, weight := range c.weights {
			total += weight
		}
		usable := w.px(width) - w.px(24)
		if c.kind == "nav" {
			usable = w.px(width) - w.px(4)
		}
		// Every column has room for its title; the weights share the rest.
		least := make([]int, len(c.weights))
		for index, title := range c.columns {
			least[index] = w.px(c.TextWidth(title) + 16)
			usable -= least[index]
		}
		usable = max(usable, 0)
		for index, weight := range c.weights {
			send(c.hwnd, lvmSetColWidth, uintptr(index), uintptr(least[index]+usable*weight/total))
		}
	}
}

// Show shows or hides the control.
func (c *Control) Show(visible bool) {
	if visible {
		procShowWindow.Call(c.hwnd, swShow)
	} else {
		procShowWindow.Call(c.hwnd, swHide)
	}
}

// Enable enables or disables it.
func (c *Control) Enable(enabled bool) {
	flag := uintptr(0)
	if enabled {
		flag = 1
	}
	procEnableWindow.Call(c.hwnd, flag)
}

// Text is the control's text.
func (c *Control) Text() string {
	length, _, _ := procGetWindowTextLen.Call(c.hwnd)
	buffer := make([]uint16, length+1)
	procGetWindowText.Call(c.hwnd, uintptr(unsafe.Pointer(&buffer[0])), length+1)
	return windows.UTF16ToString(buffer)
}

// SetText changes the text, if it differs (no flicker, no lost caret).
func (c *Control) SetText(text string) {
	if c.Text() == text {
		return
	}
	value, _ := windows.UTF16PtrFromString(text)
	procSetWindowText.Call(c.hwnd, uintptr(unsafe.Pointer(value)))
}

// Focused: the keyboard is in this control (a refresh leaves its text alone).
func (c *Control) Focused() bool {
	focus, _, _ := procGetFocus.Call()
	return focus == c.hwnd
}

// Checked / SetChecked: a check box's state.
func (c *Control) Checked() bool { return send(c.hwnd, bmGetCheck, 0, 0) == 1 }
func (c *Control) SetChecked(on bool) {
	value := uintptr(0)
	if on {
		value = 1
	}
	send(c.hwnd, bmSetCheck, value, 0)
}

// SetItems fills a drop-down list; Selected / Select its choice.
func (c *Control) SetItems(items []string) {
	send(c.hwnd, cbResetContent, 0, 0)
	for _, item := range items {
		text, _ := windows.UTF16PtrFromString(item)
		send(c.hwnd, cbAddString, 0, uintptr(unsafe.Pointer(text)))
	}
}
func (c *Control) Selected() int { return int(int32(send(c.hwnd, cbGetCurSel, 0, 0))) }
func (c *Control) Select(index int) {
	if c.Selected() != index {
		send(c.hwnd, cbSetCurSel, uintptr(index), 0)
	}
}

// SetTab selects a tab (and lays the window out for it).
func (c *Control) SetTab(index int) {
	send(c.hwnd, 0x130C /* TCM_SETCURSEL */, uintptr(index), 0)
	c.w.layout()
}

// Tab is the selected tab.
func (c *Control) Tab() int { return int(send(c.hwnd, tcmGetCurSel, 0, 0)) }

// Page is the area for a tab's controls (96-DPI units, window coordinates).
func (c *Control) Page(x, y, width, height int) (int, int, int, int) {
	w := c.w
	area := rect{0, 0, int32(w.px(width)), int32(w.px(height))}
	send(c.hwnd, tcmAdjustRect, 0, uintptr(unsafe.Pointer(&area)))
	return x + w.units(int(area.Left)), y + w.units(int(area.Top)), w.units(int(area.Right - area.Left)), w.units(int(area.Bottom - area.Top))
}

// SetRows fills a list view: one key per row (kept for the selection), cells by column.
// Rows are rewritten only when something changed; the selected key stays selected.
func (c *Control) SetRows(keys []string, rows [][]string) {
	var sig strings.Builder
	for index, row := range rows {
		sig.WriteString(keys[index])
		for _, cell := range row {
			sig.WriteString("\x1f" + cell)
		}
		sig.WriteString("\x1e")
	}
	if sig.String() == c.rowsSig {
		return
	}
	c.rowsSig = sig.String()
	selected := c.SelectedKey()
	send(c.hwnd, lvmDeleteAll, 0, 0)
	c.keys = append([]string(nil), keys...)
	for index, row := range rows {
		for column, cell := range row {
			text, _ := windows.UTF16PtrFromString(cell)
			item := lvItem{Mask: 0x1, IItem: int32(index), ISubItem: int32(column), PszText: text}
			if column == 0 {
				send(c.hwnd, lvmInsertItem, 0, uintptr(unsafe.Pointer(&item)))
			} else {
				send(c.hwnd, lvmSetItemText, uintptr(index), uintptr(unsafe.Pointer(&item)))
			}
		}
		if keys[index] == selected && selected != "" {
			state := lvItem{State: 0x3, StateMask: 0x3}
			send(c.hwnd, lvmSetItemState, uintptr(index), uintptr(unsafe.Pointer(&state)))
		}
	}
}

// SelectedKey is the key of the selected row ("" for none).
func (c *Control) SelectedKey() string {
	index := int(int32(send(c.hwnd, lvmGetNextItem, ^uintptr(0), 0x2)))
	if index < 0 || index >= len(c.keys) {
		return ""
	}
	return c.keys[index]
}

// SetClipboard puts text on the clipboard.
func (w *Window) SetClipboard(text string) error {
	data, _ := windows.UTF16FromString(text)
	if ok, _, _ := procOpenClipboard.Call(w.hwnd); ok == 0 {
		return errors.New("the clipboard is busy")
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	size := uintptr(len(data) * 2)
	memory, _, _ := procGlobalAlloc.Call(0x0002 /* GMEM_MOVEABLE */, size)
	if memory == 0 {
		return errors.New("no memory for the clipboard")
	}
	target, _, _ := procGlobalLock.Call(memory)
	copy(unsafe.Slice((*uint16)(pointer(target)), len(data)), data)
	procGlobalUnlock.Call(memory)
	procSetClipboardData.Call(13 /* CF_UNICODETEXT */, memory)
	return nil
}

func guiProc(hwnd, message, wParam, lParam uintptr) uintptr {
	windowsMu.Lock()
	w := windowsByH[hwnd]
	windowsMu.Unlock()
	if w != nil {
		switch uint32(message) {
		case wmCommand:
			id, code := uint16(wParam&0xffff), uint16(wParam>>16)
			if c := w.controls[id]; c != nil {
				switch {
				case (c.kind == "button" || c.kind == "check") && code == bnClicked && c.OnClick != nil:
					c.OnClick()
				case c.kind == "combo" && code == cbnSelChange && c.OnChange != nil:
					c.OnChange()
				}
			}
			return 0
		case wmNotify:
			header := (*nmhdr)(pointer(lParam))
			if c := w.byHandle[header.HwndFrom]; c != nil {
				switch {
				case c.kind == "tabs" && header.Code == tcnSelChange:
					w.layout()
					if c.OnChange != nil {
						c.OnChange()
					}
				case c.kind == "nav" && header.Code == lvnItemChanged:
					if c.SelectedIndex() >= 0 {
						w.layout()
						if c.OnChange != nil {
							c.OnChange()
						}
					}
				case c.kind == "list" && header.Code == lvnItemChanged && c.OnChange != nil:
					c.OnChange()
				case c.kind == "list" && header.Code == nmDblClk && c.OnDouble != nil:
					c.OnDouble()
				}
			}
			return 0
		case wmCtlColorStatic, wmCtlColorBtn:
			// Labels and check boxes on the window's own (white) background.
			color, _, _ := procGetSysColor.Call(colorWindow)
			procSetBkColor.Call(wParam, color)
			brush, _, _ := procGetSysColorBrush.Call(colorWindow)
			return brush
		case wmSize:
			w.layout()
			return 0
		case wmGetMinMaxInfo:
			info := (*[10]int32)(pointer(lParam))
			info[6], info[7] = int32(w.px(w.minW)), int32(w.px(w.minH)) // ptMinTrackSize
			return 0
		case wmDpiChanged:
			w.dpi = int(wParam & 0xffff)
			w.makeFonts()
			for _, c := range w.controls {
				send(c.hwnd, wmSetFont, w.fonts[c.font], 1)
			}
			suggested := (*rect)(pointer(lParam))
			procSetWindowPos.Call(hwnd, 0, uintptr(suggested.Left), uintptr(suggested.Top), uintptr(suggested.Right-suggested.Left), uintptr(suggested.Bottom-suggested.Top), 0x0004|0x0010)
			return 0
		case wmTimer:
			if w.OnTimer != nil {
				w.OnTimer()
			}
			return 0
		case wmApp:
			w.postMu.Lock()
			posted := w.posted
			w.posted = nil
			w.postMu.Unlock()
			for _, fn := range posted {
				fn()
			}
			return 0
		case wmClose:
			if w.OnClose != nil {
				w.OnClose()
			}
			procDestroyWindow.Call(hwnd)
			return 0
		case wmDestroy:
			windowsMu.Lock()
			delete(windowsByH, hwnd)
			windowsMu.Unlock()
			if dialogWindow == hwnd {
				dialogWindow = 0
			}
			for _, font := range w.fonts {
				procDeleteObject.Call(font)
			}
			return 0
		}
	}
	result, _, _ := procDefWindowProc.Call(hwnd, message, wParam, lParam)
	return result
}

// dialogMessage lets Tab and Enter move between a window's controls (the tray's loop calls it).
func dialogMessage(message *msg) bool {
	if dialogWindow == 0 {
		return false
	}
	handled, _, _ := procIsDialogMessage.Call(dialogWindow, uintptr(unsafe.Pointer(message)))
	return handled != 0
}
