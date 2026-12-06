package win

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
)

// AppIconPNG draws the app's icon at one size as a PNG (the Linux launcher
// and the Mac app bundle; Windows uses AppIcon's .ico).
func AppIconPNG(size int) []byte {
	const samples = 4
	disc := [3]float64{0x0f, 0x76, 0x6e}
	picture := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var r, g, b, a float64
			for sy := 0; sy < samples; sy++ {
				for sx := 0; sx < samples; sx++ {
					u := (float64(x)+(float64(sx)+0.5)/samples)/float64(size)*2 - 1
					v := (float64(y)+(float64(sy)+0.5)/samples)/float64(size)*2 - 1
					cr, cg, cb, ca := shade(u, v, disc)
					r += cr * ca
					g += cg * ca
					b += cb * ca
					a += ca
				}
			}
			pixel := color.NRGBA{A: byte(math.Round(a / (samples * samples) * 255))}
			if a > 0 {
				pixel.R, pixel.G, pixel.B = byte(math.Round(r/a)), byte(math.Round(g/a)), byte(math.Round(b/a))
			}
			picture.SetNRGBA(x, y, pixel)
		}
	}
	var out bytes.Buffer
	_ = png.Encode(&out, picture)
	return out.Bytes()
}
