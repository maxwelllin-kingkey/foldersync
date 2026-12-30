//go:build windows

package win

import (
	"image"
	"time"
	"unsafe"
)

var (
	procPrintWindow        = user32.NewProc("PrintWindow")
	procSetWindowLong      = user32.NewProc("SetWindowLongW")
	procCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC           = gdi32.NewProc("DeleteDC")
	procRedrawWindow       = user32.NewProc("RedrawWindow")
)

// Snapshot draws the window into an image without putting it in front of
// anyone (tests look at each language's window): it is placed beyond the
// screen, takes no focus and no taskbar button.
func (w *Window) Snapshot() *image.RGBA {
	const toolWindow, noActivate = 0x80, 0x08000000
	procSetWindowLong.Call(w.hwnd, ^uintptr(19) /* GWL_EXSTYLE */, wsExControlParent|toolWindow|noActivate)
	procSetWindowPos.Call(w.hwnd, 0, ^uintptr(9999), ^uintptr(9999), 0, 0, 0x0001|0x0004|0x0010|0x0040) // no size, no order, no focus, shown
	defer procShowWindow.Call(w.hwnd, swHide)
	procRedrawWindow.Call(w.hwnd, 0, 0, 0x0001|0x0100|0x0080) // invalidate, now, with children
	var area rect
	procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&area)))
	width, height := int(area.Right-area.Left), int(area.Bottom-area.Top)
	type header struct {
		Size                   uint32
		Width, Height          int32
		Planes, BitCount       uint16
		Compression, SizeImage uint32
		XPels, YPels           int32
		ClrUsed, ClrImportant  uint32
	}
	info := header{Width: int32(width), Height: int32(-height), Planes: 1, BitCount: 32}
	info.Size = uint32(unsafe.Sizeof(info))
	dc, _, _ := procCreateCompatibleDC.Call(0)
	defer procDeleteDC.Call(dc)
	var bits uintptr
	bitmap, _, _ := procCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bitmap == 0 {
		return nil
	}
	defer procDeleteObject.Call(bitmap)
	previous, _, _ := procSelectObject.Call(dc, bitmap)
	defer procSelectObject.Call(dc, previous)
	pixels := unsafe.Slice((*byte)(pointer(bits)), width*height*4)
	middle := (height/2*width + width/2) * 4
	for try := 0; try < 20; try++ {
		procPrintWindow.Call(w.hwnd, dc, 2 /* PW_RENDERFULLCONTENT */)
		if pixels[middle]|pixels[middle+1]|pixels[middle+2] != 0 {
			break
		}
		time.Sleep(50 * time.Millisecond) // the system has not drawn it yet
	}
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	for i := 0; i < len(pixels); i += 4 {
		out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = pixels[i+2], pixels[i+1], pixels[i], 255
	}
	return out
}
