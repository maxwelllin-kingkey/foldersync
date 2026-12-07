package win

import (
	"bytes"
	"encoding/binary"
	"math"
)

// AppIcon draws the app's icon (a folder with two sync arrows on a teal
// disc) and returns it in .ico format: 32-bit, 32×32 and 16×16. syncing
// draws an amber disc instead, for the tray while files are moving.
func AppIcon(syncing bool) []byte {
	sizes := []int{32, 16}
	images := make([][]byte, len(sizes))
	for i, size := range sizes {
		images[i] = bitmap(size, syncing)
	}
	var out bytes.Buffer
	binary.Write(&out, binary.LittleEndian, [3]uint16{0, 1, uint16(len(sizes))})
	offset := 6 + 16*len(sizes)
	for i, size := range sizes {
		entry := struct {
			Width, Height, Colors, Reserved uint8
			Planes, Bits                    uint16
			Size, Offset                    uint32
		}{uint8(size), uint8(size), 0, 0, 1, 32, uint32(len(images[i])), uint32(offset)}
		binary.Write(&out, binary.LittleEndian, entry)
		offset += len(images[i])
	}
	for _, image := range images {
		out.Write(image)
	}
	return out.Bytes()
}

// bitmap is one icon image: a BITMAPINFOHEADER, BGRA rows bottom-up, an AND mask.
func bitmap(size int, syncing bool) []byte {
	const samples = 4
	disc := [3]float64{0x0f, 0x76, 0x6e}
	if syncing {
		disc = [3]float64{0xd9, 0x77, 0x06}
	}
	pixels := make([]byte, size*size*4)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var r, g, b, a float64
			for sy := 0; sy < samples; sy++ {
				for sx := 0; sx < samples; sx++ {
					// Unit coordinates, origin at the centre, y down.
					u := (float64(x)+(float64(sx)+0.5)/samples)/float64(size)*2 - 1
					v := (float64(y)+(float64(sy)+0.5)/samples)/float64(size)*2 - 1
					cr, cg, cb, ca := shade(u, v, disc)
					r += cr * ca
					g += cg * ca
					b += cb * ca
					a += ca
				}
			}
			n := float64(samples * samples)
			alpha := a / n
			index := ((size-1-y)*size + x) * 4
			if alpha > 0 {
				pixels[index+0] = byte(math.Round(b / a))
				pixels[index+1] = byte(math.Round(g / a))
				pixels[index+2] = byte(math.Round(r / a))
			}
			pixels[index+3] = byte(math.Round(alpha * 255))
		}
	}
	var out bytes.Buffer
	header := struct {
		Size                        uint32
		Width, Height               int32
		Planes, Bits                uint16
		Compression, ImageSize      uint32
		XPerMeter, YPerMeter        int32
		ColorsUsed, ColorsImportant uint32
	}{40, int32(size), int32(size * 2), 1, 32, 0, uint32(len(pixels)), 0, 0, 0, 0}
	binary.Write(&out, binary.LittleEndian, header)
	out.Write(pixels)
	maskRow := ((size + 31) / 32) * 4
	out.Write(make([]byte, maskRow*size))
	return out.Bytes()
}

// shade is the colour and coverage at a point: the disc, the folder on it, the arrows on the folder.
func shade(u, v float64, disc [3]float64) (r, g, b, a float64) {
	if u*u+v*v > 0.96 {
		return 0, 0, 0, 0
	}
	white := [3]float64{255, 255, 255}
	// Folder: a tab and a body.
	inBody := u > -0.55 && u < 0.55 && v > -0.25 && v < 0.45
	inTab := u > -0.55 && u < -0.1 && v > -0.4 && v <= -0.25
	if inBody || inTab {
		// Two short arrows across the body: a band with a head, in the disc colour.
		arrow := func(cy, dir float64) bool {
			shaft := math.Abs(v-cy) < 0.045 && u > -0.3 && u < 0.3
			tipX := 0.3 * dir
			head := math.Abs(v-cy) < 0.14-(math.Abs(u-tipX))*0.9 && (u-tipX)*dir <= 0 && (u-tipX)*dir > -0.16
			return shaft || head
		}
		if arrow(0.02, 1) || arrow(0.22, -1) {
			return disc[0], disc[1], disc[2], 1
		}
		return white[0], white[1], white[2], 1
	}
	return disc[0], disc[1], disc[2], 1
}
