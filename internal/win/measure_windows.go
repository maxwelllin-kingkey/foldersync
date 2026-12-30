//go:build windows

package win

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// Measuring text: labels and buttons are as large as their text needs, so a
// window laid out in one language also fits the others.

var (
	procGetWindowRect  = user32.NewProc("GetWindowRect")
	procScreenToClient = user32.NewProc("ScreenToClient")
	procGetWindowLong  = user32.NewProc("GetWindowLongW")
)

// measure is the size of the control's text (96-DPI units), wrapped at width (0: not wrapped).
func (c *Control) measure(width int) (int, int) { return c.measureText(c.Text(), width) }

// TextWidth is what a text needs on one line in the control's font.
func (c *Control) TextWidth(text string) int {
	width, _ := c.measureText(text, 0)
	return width
}

func (c *Control) measureText(text string, width int) (int, int) {
	if text == "" {
		text = " "
	}
	value, err := windows.UTF16FromString(text)
	if err != nil {
		return 0, 0
	}
	dc, _, _ := procGetDC.Call(c.hwnd)
	if dc == 0 {
		return 0, 0
	}
	defer procReleaseDC.Call(c.hwnd, dc)
	previous, _, _ := procSelectObject.Call(dc, c.w.fonts[c.font])
	defer procSelectObject.Call(dc, previous)
	const calcRect, wordBreak, noPrefix = 0x400, 0x10, 0x800
	flags := uintptr(calcRect | noPrefix)
	area := rect{}
	if width > 0 {
		flags |= wordBreak
		area.Right = int32(c.w.px(width))
	}
	procDrawText.Call(dc, uintptr(unsafe.Pointer(&value[0])), ^uintptr(0), uintptr(unsafe.Pointer(&area)), flags)
	up := func(pixels int32) int { return (int(pixels)*96 + c.w.dpi - 1) / c.w.dpi }
	return up(area.Right), up(area.Bottom)
}

// Width is what the control needs for its text on one line: a button with
// its padding, a check box with its box.
func (c *Control) Width() int {
	width, _ := c.measure(0)
	switch c.kind {
	case "button":
		return max(80, width+28)
	case "check":
		return width + 24
	}
	return width
}

// Height is what a label needs for its text at this width.
func (c *Control) Height(width int) int {
	_, height := c.measure(width)
	return height
}

// Fits: the control is large enough for its text (lists: for their column titles).
func (c *Control) Fits() bool {
	_, _, width, height, _ := c.Bounds()
	switch c.kind {
	case "label":
		wide, high := c.measure(width)
		return wide <= width+1 && high <= height+1
	case "check":
		wide, high := c.measure(width - 24)
		return wide <= width-23 && high <= height
	case "button":
		return c.Width() <= width+1 && height >= 28
	case "group":
		return c.Width() <= width
	case "list":
		for index := range c.weights {
			// LVM_GETCOLUMNWIDTH
			if column := int(send(c.hwnd, 0x101D, uintptr(index), 0)); c.TextWidth(c.columns[index])+12 > c.w.units(column) {
				return false
			}
		}
	}
	return true
}

// Bounds is where the control is (96-DPI units, in the window), and whether it shows.
func (c *Control) Bounds() (x, y, width, height int, shown bool) {
	var area rect
	procGetWindowRect.Call(c.hwnd, uintptr(unsafe.Pointer(&area)))
	corner := [2]int32{area.Left, area.Top}
	procScreenToClient.Call(c.w.hwnd, uintptr(unsafe.Pointer(&corner)))
	style, _, _ := procGetWindowLong.Call(c.hwnd, ^uintptr(15) /* GWL_STYLE */)
	return c.w.units(int(corner[0])), c.w.units(int(corner[1])), c.w.units(int(area.Right - area.Left)), c.w.units(int(area.Bottom - area.Top)), style&wsVisible != 0
}

// Kind is the kind of control ("label", "button", "check", "list"…).
func (c *Control) Kind() string { return c.kind }

// Controls are the window's controls.
func (w *Window) Controls() []*Control {
	list := make([]*Control, 0, len(w.controls))
	for _, c := range w.controls {
		list = append(list, c)
	}
	return list
}

// Size is the window's inside (96-DPI units).
func (w *Window) Size() (int, int) {
	var client rect
	procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&client)))
	return w.units(int(client.Right)), w.units(int(client.Bottom))
}
