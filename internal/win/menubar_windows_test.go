package win

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"unsafe"
)

var (
	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
	procGetPixel               = gdi32.NewProc("GetPixel")
)

// drawn draws one bar item as the menu would (measure, then draw) into a
// bitmap and returns its pixels.
func drawn(t *testing.T, title string, share float64) *image.RGBA {
	t.Helper()
	tray := &Tray{bars: []MenuItem{{Title: title, ShowBar: true, Bar: share}}}
	measure := measureItem{CtlType: odtMenu, ItemData: 1}
	if !tray.measureBar(uintptr(unsafe.Pointer(&measure))) {
		t.Fatal("not measured")
	}
	width, height := int32(measure.ItemWidth), int32(measure.ItemHeight)
	screen, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, screen)
	dc, _, _ := procCreateCompatibleDC.Call(screen)
	defer procDeleteDC.Call(dc)
	bitmap, _, _ := procCreateCompatibleBitmap.Call(screen, uintptr(width), uintptr(height))
	defer procDeleteObject.Call(bitmap)
	procSelectObject.Call(dc, bitmap)
	draw := drawItem{CtlType: odtMenu, HDC: dc, Item: rect{Right: width, Bottom: height}, ItemData: 1}
	if !tray.drawBar(uintptr(unsafe.Pointer(&draw))) {
		t.Fatal("not drawn")
	}
	out := image.NewRGBA(image.Rect(0, 0, int(width), int(height)))
	for y := int32(0); y < height; y++ {
		for x := int32(0); x < width; x++ {
			c, _, _ := procGetPixel.Call(dc, uintptr(x), uintptr(y))
			out.Set(int(x), int(y), color.RGBA{byte(c), byte(c >> 8), byte(c >> 16), 255})
		}
	}
	return out
}

func TestMenuBarDrawn(t *testing.T) {
	for _, tc := range []struct {
		share float64
		r     byte
	}{{0.3, 0}, {0.85, 230}, {1, 209}} {
		img := drawn(t, "今日中繼 600 MB / 2.0 GB（30%）", tc.share)
		bounds := img.Bounds()
		// The bar's row: the colored part starts at the left of the bar and ends at the share.
		row := bounds.Max.Y - 1 - bounds.Max.Y/8
		colored := 0
		for x := 0; x < bounds.Max.X; x++ {
			c := img.RGBAAt(x, row)
			if c.R == tc.r && c.B != c.G {
				colored++
			}
		}
		if colored == 0 {
			t.Fatalf("share %.2f: no bar of the expected color on row %d", tc.share, row)
		}
		if dir := os.Getenv("FOLDERSYNC_SHOT"); dir != "" {
			file, _ := os.Create(filepath.Join(dir, fmt.Sprintf("menubar-%d.png", int(tc.share*100))))
			_ = png.Encode(file, img)
			file.Close()
		}
	}
}
