//go:build windows

package win

import (
	"image"
	"unsafe"
)

// A picture in the settings window (a room's QR code): a static control that
// shows a bitmap centred in it, drawn by the program at the screen's pixels.

var (
	procCreateDIBSection = gdi32.NewProc("CreateDIBSection")
)

const (
	ssBitmap      = 0x000E
	ssCenterImage = 0x0200
	stmSetImage   = 0x0172
	imageBitmap   = 0
	biRGB         = 0
	dibRGBColors  = 0
)

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

// Picture is an empty picture; SetImage gives it one.
func (w *Window) Picture() *Control {
	return w.add("STATIC", "", ssBitmap|ssCenterImage, 0, "picture", 0)
}

// Pixels is a length in the window's units (96 DPI) on this screen.
func (w *Window) Pixels(units int) int { return w.px(units) }

// SetImage shows picture, pixel for pixel (no scaling), centred in the
// control; nil clears it. The bitmap is 24-bit, without alpha, so the
// control keeps the one handed over (no copy) and it is freed on the next.
func (c *Control) SetImage(picture image.Image) {
	var bitmap uintptr
	if picture != nil {
		bitmap = dibOf(picture)
	}
	previous := send(c.hwnd, stmSetImage, imageBitmap, bitmap)
	if previous != 0 {
		procDeleteObject.Call(previous)
	}
}

func dibOf(picture image.Image) uintptr {
	bounds := picture.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 {
		return 0
	}
	header := bitmapInfoHeader{Width: int32(width), Height: -int32(height), Planes: 1, BitCount: 24, Compression: biRGB}
	header.Size = uint32(unsafe.Sizeof(header))
	var bits uintptr
	bitmap, _, _ := procCreateDIBSection.Call(0, uintptr(unsafe.Pointer(&header)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bitmap == 0 || bits == 0 {
		return 0
	}
	stride := (width*3 + 3) &^ 3
	pixels := unsafe.Slice((*byte)(pointer(bits)), stride*height)
	for y := 0; y < height; y++ {
		row := pixels[y*stride:]
		for x := 0; x < width; x++ {
			r, g, b, _ := picture.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
			row[x*3], row[x*3+1], row[x*3+2] = byte(b>>8), byte(g>>8), byte(r>>8)
		}
	}
	return bitmap
}
