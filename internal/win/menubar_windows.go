package win

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// A menu item with a bar (MenuItem.ShowBar): drawn by the tray itself
// (an owner-drawn item), the title on one line and a filled bar below it.

var (
	procSystemParametersInfo = user32.NewProc("SystemParametersInfoW")
	procGetDC                = user32.NewProc("GetDC")
	procReleaseDC            = user32.NewProc("ReleaseDC")
	procFillRect             = user32.NewProc("FillRect")
	procDrawText             = user32.NewProc("DrawTextW")
	procCreateFontIndirect   = gdi32.NewProc("CreateFontIndirectW")
	procSelectObject         = gdi32.NewProc("SelectObject")
	procSetBkMode            = gdi32.NewProc("SetBkMode")
	procSetTextColor         = gdi32.NewProc("SetTextColor")
	procCreateSolidBrush     = gdi32.NewProc("CreateSolidBrush")
	procGetDeviceCaps        = gdi32.NewProc("GetDeviceCaps")
	procGetTextExtent        = gdi32.NewProc("GetTextExtentPoint32W")
)

const (
	mfOwnerDraw   = 0x0100
	wmMeasureItem = 0x002C
	wmDrawItem    = 0x002B
	odtMenu       = 1
	colorMenu     = 4
	colorGrayText = 17
	smCxMenuCheck = 71
	logPixelsY    = 90
	dtSingleLine  = 0x0020
	dtNoPrefix    = 0x0800
	dtVCenter     = 0x0004
	transparent   = 1
)

type logFont struct {
	Height, Width, Escapement, Orientation, Weight                                              int32
	Italic, Underline, StrikeOut, CharSet, OutPrecision, ClipPrecision, Quality, PitchAndFamily byte
	FaceName                                                                                    [32]uint16
}

type nonClientMetrics struct {
	CbSize                                                              uint32
	BorderWidth, ScrollWidth, ScrollHeight, CaptionWidth, CaptionHeight int32
	CaptionFont                                                         logFont
	SmCaptionWidth, SmCaptionHeight                                     int32
	SmCaptionFont                                                       logFont
	MenuWidth, MenuHeight                                               int32
	MenuFont, StatusFont, MessageFont                                   logFont
	PaddedBorderWidth                                                   int32
}

type measureItem struct {
	CtlType, CtlID, ItemID, ItemWidth, ItemHeight uint32
	ItemData                                      uintptr
}

type drawItem struct {
	CtlType, CtlID, ItemID, ItemAction, ItemState uint32
	HwndItem, HDC                                 uintptr
	Item                                          rect
	ItemData                                      uintptr
}

// menuFont is the font menus use (made per menu, deleted after).
func menuFont() uintptr {
	var metrics nonClientMetrics
	metrics.CbSize = uint32(unsafe.Sizeof(metrics))
	const spiGetNonClientMetrics = 0x0029
	if ok, _, _ := procSystemParametersInfo.Call(spiGetNonClientMetrics, uintptr(metrics.CbSize), uintptr(unsafe.Pointer(&metrics)), 0); ok == 0 {
		return 0
	}
	font, _, _ := procCreateFontIndirect.Call(uintptr(unsafe.Pointer(&metrics.MenuFont)))
	return font
}

// barLayout is one bar item's measures, in pixels at the screen's DPI.
type barLayout struct{ left, right, pad, gap, bar, textHeight, textWidth int32 }

func layoutBar(dc uintptr, title string) barLayout {
	dpi, _, _ := procGetDeviceCaps.Call(dc, logPixelsY)
	if dpi == 0 {
		dpi = 96
	}
	scale := func(v int32) int32 { return v * int32(dpi) / 96 }
	check, _, _ := procGetSystemMetrics.Call(smCxMenuCheck)
	text, _ := windows.UTF16FromString(title)
	var size struct{ CX, CY int32 }
	procGetTextExtent.Call(dc, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)-1), uintptr(unsafe.Pointer(&size)))
	return barLayout{left: int32(check) + scale(10), right: scale(14), pad: scale(4), gap: scale(5), bar: scale(6),
		textHeight: size.CY, textWidth: size.CX}
}

func (t *Tray) barItem(data uintptr) (MenuItem, bool) {
	index := int(data) - 1
	if index < 0 || index >= len(t.bars) {
		return MenuItem{}, false
	}
	return t.bars[index], true
}

func (t *Tray) measureBar(lParam uintptr) bool {
	measure := (*measureItem)(pointer(lParam))
	item, ok := t.barItem(measure.ItemData)
	if measure.CtlType != odtMenu || !ok {
		return false
	}
	dc, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, dc)
	font := menuFont()
	if font != 0 {
		old, _, _ := procSelectObject.Call(dc, font)
		defer func() { procSelectObject.Call(dc, old); procDeleteObject.Call(font) }()
	}
	layout := layoutBar(dc, item.Title)
	width := layout.textWidth
	if minimum := layout.textHeight * 12; width < minimum {
		width = minimum
	}
	measure.ItemWidth = uint32(layout.left + width + layout.right)
	measure.ItemHeight = uint32(layout.pad*2 + layout.textHeight + layout.gap + layout.bar)
	return true
}

// rgb is a GDI color (0x00bbggrr).
func rgb(r, g, b byte) uintptr { return uintptr(r) | uintptr(g)<<8 | uintptr(b)<<16 }

// BarColor picks the bar's color from how full it is: blue, orange from 80%, red when full.
func BarColor(share float64) (r, g, b byte) {
	switch {
	case share >= 1:
		return 209, 52, 56
	case share >= 0.8:
		return 230, 140, 0
	default:
		return 0, 120, 212
	}
}

func (t *Tray) drawBar(lParam uintptr) bool {
	draw := (*drawItem)(pointer(lParam))
	item, ok := t.barItem(draw.ItemData)
	if draw.CtlType != odtMenu || !ok {
		return false
	}
	dc := draw.HDC
	area := draw.Item
	background, _, _ := procGetSysColorBrush.Call(colorMenu)
	procFillRect.Call(dc, uintptr(unsafe.Pointer(&area)), background)
	font := menuFont()
	if font != 0 {
		old, _, _ := procSelectObject.Call(dc, font)
		defer func() { procSelectObject.Call(dc, old); procDeleteObject.Call(font) }()
	}
	layout := layoutBar(dc, item.Title)
	textColor, _, _ := procGetSysColor.Call(colorGrayText)
	procSetTextColor.Call(dc, textColor)
	procSetBkMode.Call(dc, transparent)
	text, _ := windows.UTF16FromString(item.Title)
	textArea := rect{Left: area.Left + layout.left, Top: area.Top + layout.pad, Right: area.Right - layout.right, Bottom: area.Top + layout.pad + layout.textHeight}
	procDrawText.Call(dc, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)-1), uintptr(unsafe.Pointer(&textArea)), dtSingleLine|dtNoPrefix|dtVCenter)

	track := rect{Left: textArea.Left, Top: textArea.Bottom + layout.gap, Right: textArea.Right, Bottom: textArea.Bottom + layout.gap + layout.bar}
	trackBrush, _, _ := procCreateSolidBrush.Call(rgb(218, 218, 218))
	procFillRect.Call(dc, uintptr(unsafe.Pointer(&track)), trackBrush)
	procDeleteObject.Call(trackBrush)
	share := item.Bar
	if share < 0 {
		share = 0
	}
	if share > 1 {
		share = 1
	}
	filled := track
	filled.Right = track.Left + int32(float64(track.Right-track.Left)*share)
	if share > 0 && filled.Right <= filled.Left {
		filled.Right = filled.Left + 2 // a little used shows as a little
	}
	if filled.Right > filled.Left {
		r, g, b := BarColor(share)
		fillBrush, _, _ := procCreateSolidBrush.Call(rgb(r, g, b))
		procFillRect.Call(dc, uintptr(unsafe.Pointer(&filled)), fillBrush)
		procDeleteObject.Call(fillBrush)
	}
	return true
}
