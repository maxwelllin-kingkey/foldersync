package app

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"sync"

	"rsc.io/qr"
)

// PhoneLink is the link of a room's QR code. A phone with the FolderSync app
// opens the app for it and joins the room (the site's app-links.ts claims
// this path); on any other device it is a page with where to get the app.
func PhoneLink(origin, room string) string {
	return strings.TrimRight(origin, "/") + "/foldersync/app/" + room
}

// The app's icon, in the middle of every QR code it shows, so it reads as
// FolderSync's (the same picture as the phone apps' icon, corners rounded).
//
//go:embed qr-logo.png
var qrLogoPNG []byte

var qrLogo = sync.OnceValue(func() image.Image {
	logo, err := png.Decode(bytes.NewReader(qrLogoPNG))
	if err != nil {
		panic("qr-logo.png: " + err.Error())
	}
	return logo
})

// qrLogoShare is how wide the logo is next to the code (quiet zone left
// out). Its square, white margin included, covers about 7% of the modules:
// well inside what the highest error correction (30%) restores.
const qrLogoShare = 0.22

// QRCode is the QR code of text: the highest error correction, so the logo
// over its middle costs nothing a camera needs.
func QRCode(text string) (*qr.Code, error) {
	return qr.Encode(text, qr.H)
}

// QRCodeImage draws text's QR code, scale pixels a module, with the standard
// quiet zone of four modules and the app's logo in the middle.
func QRCodeImage(text string, scale int) (image.Image, error) {
	code, err := QRCode(text)
	if err != nil {
		return nil, err
	}
	if scale < 1 {
		scale = 1
	}
	side := (code.Size + 8) * scale
	picture := image.NewNRGBA(image.Rect(0, 0, side, side))
	white, black := color.NRGBA{255, 255, 255, 255}, color.NRGBA{0, 0, 0, 255}
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			mx, my := x/scale-4, y/scale-4
			if mx >= 0 && my >= 0 && mx < code.Size && my < code.Size && code.Black(mx, my) {
				picture.SetNRGBA(x, y, black)
			} else {
				picture.SetNRGBA(x, y, white)
			}
		}
	}
	logoSide := int(float64(code.Size*scale)*qrLogoShare + 0.5)
	margin := scale
	if logoSide < 8 {
		return picture, nil
	}
	start := (side - logoSide) / 2
	for y := start - margin; y < start+logoSide+margin; y++ {
		for x := start - margin; x < start+logoSide+margin; x++ {
			picture.SetNRGBA(x, y, white)
		}
	}
	drawScaled(picture, qrLogo(), image.Rect(start, start, start+logoSide, start+logoSide))
	return picture, nil
}

// drawScaled draws source over target's area, averaging the source pixels
// each target pixel covers (the logo only ever shrinks).
func drawScaled(target *image.NRGBA, source image.Image, area image.Rectangle) {
	bounds := source.Bounds()
	for y := area.Min.Y; y < area.Max.Y; y++ {
		sy0 := bounds.Min.Y + (y-area.Min.Y)*bounds.Dy()/area.Dy()
		sy1 := max(sy0+1, bounds.Min.Y+(y-area.Min.Y+1)*bounds.Dy()/area.Dy())
		for x := area.Min.X; x < area.Max.X; x++ {
			sx0 := bounds.Min.X + (x-area.Min.X)*bounds.Dx()/area.Dx()
			sx1 := max(sx0+1, bounds.Min.X+(x-area.Min.X+1)*bounds.Dx()/area.Dx())
			var r, g, b, a, n float64
			for sy := sy0; sy < sy1; sy++ {
				for sx := sx0; sx < sx1; sx++ {
					c := color.NRGBAModel.Convert(source.At(sx, sy)).(color.NRGBA)
					alpha := float64(c.A) / 255
					r += float64(c.R) * alpha
					g += float64(c.G) * alpha
					b += float64(c.B) * alpha
					a += alpha
					n++
				}
			}
			coverage := a / n
			under := target.NRGBAAt(x, y)
			mix := func(sum float64, base uint8) uint8 {
				return uint8(sum/n + float64(base)*(1-coverage) + 0.5)
			}
			target.SetNRGBA(x, y, color.NRGBA{mix(r, under.R), mix(g, under.G), mix(b, under.B), 255})
		}
	}
}

// QRCodeDataURL is text's QR code (QRCodeImage) as a PNG data URL.
func QRCodeDataURL(text string, scale int) (string, error) {
	picture, err := QRCodeImage(text, scale)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := png.Encode(&out, picture); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(out.Bytes()), nil
}
