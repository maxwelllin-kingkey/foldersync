package engine

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	_ "image/gif" // decoders for thumbnails
	"image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"streaming-cdn-sync/internal/pcp"
)

// Thumbnails: a member looking through a folder (a phone) asks a device that
// holds a picture for a small JPEG of it rather than fetching the file. The
// request is a control packet; the answer comes like a piece (markers and
// chunks under the request's id), or a piece-reject. A device that does not
// know the request does not answer: the asker gives up after thumbTimeout.

const (
	// ThumbSide: the longer side of a thumbnail, in pixels.
	ThumbSide = 320
	// thumbFileLimit / thumbPixelLimit: larger pictures are not decoded.
	thumbFileLimit  = 64 << 20
	thumbPixelLimit = 60_000_000
	thumbTimeout    = 15 * time.Second
)

type thumbRequest struct {
	T         string `json:"t"`
	FileID    string `json:"fileId"`
	RequestID uint32 `json:"requestId"`
}

// Thumbnailable: a file of this name can have a thumbnail made of it.
func Thumbnailable(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif":
		return true
	}
	return false
}

// ErrNoThumbnail: no connected device made a thumbnail of the file.
var ErrNoThumbnail = errors.New("no thumbnail")

// Thumbnail asks the connected devices that have folderID for a thumbnail
// (a JPEG) of the content root, one after another.
func (e *Engine) Thumbnail(ctx context.Context, folderID, root string) ([]byte, error) {
	fileID := pcp.FileID(root)
	var asked bool
	for _, peer := range e.syncPeers() {
		e.mu.Lock()
		_, offers := peer.offers[folderID]
		usable := offers && peer.device != "" && !peer.web
		e.mu.Unlock()
		if !usable {
			continue
		}
		asked = true
		if data, err := e.transfers.requestThumb(ctx, peer, fileID); err == nil {
			return data, nil
		} else if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if !asked {
		return nil, errors.New("no device that has the folder is connected")
	}
	return nil, ErrNoThumbnail
}

func (t *transfers) requestThumb(ctx context.Context, peer *peerState, fileID string) ([]byte, error) {
	t.mu.Lock()
	t.nextID++
	requestID := t.nextID
	waiting := &pieceWait{peerID: peer.peer.ID, size: -1, done: make(chan pieceResult, 1)}
	t.waits[requestID] = waiting
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		delete(t.waits, requestID)
		t.mu.Unlock()
	}()
	if err := peer.peer.SendControl(thumbRequest{T: "thumb-request", FileID: fileID, RequestID: requestID}); err != nil {
		return nil, err
	}
	select {
	case result := <-waiting.done:
		if result.err == nil {
			t.fetchedBytes.Add(int64(len(result.data)))
		}
		return result.data, result.err
	case <-time.After(thumbTimeout):
		return nil, errors.New("no thumbnail in time")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// serveThumb answers a thumbnail request for a file this device holds.
func (t *transfers) serveThumb(peer *peerState, request thumbRequest) {
	reject := func(reason string) {
		_ = peer.peer.SendControl(pieceReject{T: "piece-reject", RequestID: request.RequestID, Reason: reason})
	}
	full, _, ok := t.localFile(request.FileID)
	if !ok || !Thumbnailable(full) {
		reject("unavailable")
		return
	}
	select {
	case t.thumbs <- struct{}{}:
		defer func() { <-t.thumbs }()
	case <-time.After(thumbTimeout / 2):
		reject("busy")
		return
	}
	data, err := MakeThumbnail(full)
	if err != nil {
		reject("unavailable")
		return
	}
	if peer.peer.Relayed() && t.engine.config.Relay.Left() <= 0 {
		reject("relay_quota")
		return
	}
	if t.sendData(peer, request.RequestID, data) && peer.peer.Relayed() {
		t.engine.config.Relay.Add(len(data))
	}
}

// MakeThumbnail is a JPEG of the picture at path, ThumbSide pixels on its
// longer side at most, turned upright as its EXIF orientation says.
func MakeThumbnail(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() > thumbFileLimit {
		return nil, ErrNoThumbnail
	}
	config, _, err := image.DecodeConfig(file)
	if err != nil || config.Width <= 0 || config.Height <= 0 || config.Width*config.Height > thumbPixelLimit {
		return nil, ErrNoThumbnail
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	picture, _, err := image.Decode(file)
	if err != nil {
		return nil, ErrNoThumbnail
	}
	orientation := 1
	if _, err := file.Seek(0, io.SeekStart); err == nil {
		orientation = jpegOrientation(io.LimitReader(file, 256<<10))
	}
	small := upright(shrink(picture, ThumbSide), orientation)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, small, &jpeg.Options{Quality: 75}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// shrink scales picture down to side pixels on its longer side (never up),
// each pixel the average of a few samples of the area it covers.
func shrink(picture image.Image, side int) *image.RGBA {
	bounds := picture.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	w, h := width, height
	if w > side || h > side {
		if w >= h {
			w, h = side, max(1, height*side/width)
		} else {
			w, h = max(1, width*side/height), side
		}
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	const samples = 3
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var r, g, b, a uint32
			for sy := 0; sy < samples; sy++ {
				for sx := 0; sx < samples; sx++ {
					px := bounds.Min.X + (x*samples+sx)*width/(w*samples)
					py := bounds.Min.Y + (y*samples+sy)*height/(h*samples)
					cr, cg, cb, ca := picture.At(px, py).RGBA()
					r, g, b, a = r+cr, g+cg, b+cb, a+ca
				}
			}
			n := uint32(samples * samples)
			out.SetRGBA(x, y, color.RGBA{uint8(r / n >> 8), uint8(g / n >> 8), uint8(b / n >> 8), uint8(a / n >> 8)})
		}
	}
	return out
}

// upright turns picture as an EXIF orientation (1-8) says it is to be shown.
func upright(picture *image.RGBA, orientation int) image.Image {
	if orientation < 2 || orientation > 8 {
		return picture
	}
	b := picture.Bounds()
	w, h := b.Dx(), b.Dy()
	swap := orientation >= 5
	ow, oh := w, h
	if swap {
		ow, oh = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, ow, oh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var nx, ny int
			switch orientation {
			case 2:
				nx, ny = w-1-x, y
			case 3:
				nx, ny = w-1-x, h-1-y
			case 4:
				nx, ny = x, h-1-y
			case 5:
				nx, ny = y, x
			case 6:
				nx, ny = h-1-y, x
			case 7:
				nx, ny = h-1-y, w-1-x
			case 8:
				nx, ny = y, w-1-x
			}
			out.SetRGBA(nx, ny, picture.RGBAAt(x, y))
		}
	}
	return out
}

// jpegOrientation reads the EXIF orientation of a JPEG (1 when it has none).
func jpegOrientation(r io.Reader) int {
	data, err := io.ReadAll(r)
	if err != nil || len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 1
	}
	for at := 2; at+4 <= len(data); {
		if data[at] != 0xFF {
			return 1
		}
		marker := data[at+1]
		length := int(binary.BigEndian.Uint16(data[at+2:]))
		if marker == 0xDA || length < 2 || at+2+length > len(data) {
			return 1
		}
		segment := data[at+4 : at+2+length]
		if marker == 0xE1 && len(segment) > 14 && string(segment[:6]) == "Exif\x00\x00" {
			return tiffOrientation(segment[6:])
		}
		at += 2 + length
	}
	return 1
}

func tiffOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 1
	}
	ifd := int(order.Uint32(tiff[4:]))
	if ifd+2 > len(tiff) {
		return 1
	}
	count := int(order.Uint16(tiff[ifd:]))
	for i := 0; i < count; i++ {
		entry := ifd + 2 + i*12
		if entry+12 > len(tiff) {
			return 1
		}
		if order.Uint16(tiff[entry:]) == 0x0112 {
			value := int(order.Uint16(tiff[entry+8:]))
			if value >= 1 && value <= 8 {
				return value
			}
			return 1
		}
	}
	return 1
}
