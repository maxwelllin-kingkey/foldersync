// makeicon writes the app icon at build time: an .ico (internal/win.AppIcon)
// for embedding in the Windows executable; for a name ending in .icns, the
// Mac app bundle's icon (PNG images at 128, 256, 512 and 1024 pixels); for
// .png, one PNG of the size given after the name (the Android app's).
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"strconv"
	"strings"

	"streaming-cdn-sync/internal/win"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Println("usage: makeicon <out.ico|out.icns|out.png size>")
		os.Exit(2)
	}
	data := win.AppIcon(false)
	switch {
	case strings.HasSuffix(os.Args[1], ".icns"):
		data = icns()
	case strings.HasSuffix(os.Args[1], ".png") && len(os.Args) == 3:
		size, err := strconv.Atoi(os.Args[2])
		if err != nil || size < 16 || size > 1024 {
			fmt.Println("size: 16 to 1024")
			os.Exit(2)
		}
		data = win.AppIconPNG(size)
	}
	if err := os.WriteFile(os.Args[1], data, 0o644); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}

// icns: "icns", the file's length, then each image as its type, its length
// (with this 8-byte header) and a PNG.
func icns() []byte {
	var body bytes.Buffer
	for _, image := range []struct {
		kind string
		size int
	}{{"ic07", 128}, {"ic08", 256}, {"ic09", 512}, {"ic10", 1024}} {
		png := win.AppIconPNG(image.size)
		body.WriteString(image.kind)
		_ = binary.Write(&body, binary.BigEndian, uint32(8+len(png)))
		body.Write(png)
	}
	var out bytes.Buffer
	out.WriteString("icns")
	_ = binary.Write(&out, binary.BigEndian, uint32(8+body.Len()))
	out.Write(body.Bytes())
	return out.Bytes()
}
