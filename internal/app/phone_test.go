package app

import (
	"bytes"
	"encoding/base64"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"
)

// A room's QR code carries the link the phone apps open, and its picture is
// a whole number of pixels a module, quiet zone included, so it scans.
func TestPhoneQRCode(t *testing.T) {
	room := NewRoomCode()
	link := PhoneLink("https://example.test/", room)
	if link != "https://example.test/foldersync/app/"+room {
		t.Fatalf("link %q", link)
	}
	code, err := QRCode(link)
	if err != nil {
		t.Fatal(err)
	}
	url, err := QRCodeDataURL(link, 6)
	if err != nil {
		t.Fatal(err)
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(url, "data:image/png;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	picture, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if side := picture.Bounds().Dx(); side != (code.Size+8)*6 || picture.Bounds().Dy() != side {
		t.Fatalf("picture %v for %d modules", picture.Bounds(), code.Size)
	}
	if code.Size > 45 {
		t.Fatalf("a %d-module code is too dense for a phone across a desk", code.Size)
	}
	// The logo sits in the middle: the centre is the logo's green, not a module.
	middle := color.NRGBAModel.Convert(picture.At(picture.Bounds().Dx()/2, picture.Bounds().Dy()/2+picture.Bounds().Dy()/12)).(color.NRGBA)
	if middle.G < 0x60 || middle.R > 0x40 {
		t.Fatalf("no logo in the middle: %v", middle)
	}
	// FOLDERSYNC_QR_OUT=<file.png>: keep the picture, to scan it with a decoder.
	if out := os.Getenv("FOLDERSYNC_QR_OUT"); out != "" {
		if err := os.WriteFile(out, data, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %s", out, link)
	}
}
