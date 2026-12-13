package engine

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"

	"streaming-cdn-sync/internal/testroom"
)

// picture is a JPEG w×h, red on its left half and blue on its right, with an
// EXIF orientation when orientation > 0.
func picture(t *testing.T, w, h, orientation int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{220, 20, 20, 255}
			if x >= w/2 {
				c = color.RGBA{20, 20, 220, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	data := out.Bytes()
	if orientation == 0 {
		return data
	}
	// APP1 Exif, big-endian TIFF, one IFD entry: orientation (SHORT).
	tiff := []byte{'M', 'M', 0, 42, 0, 0, 0, 8, 0, 1, 0x01, 0x12, 0, 3, 0, 0, 0, 1, 0, byte(orientation), 0, 0, 0, 0, 0, 0}
	segment := append([]byte("Exif\x00\x00"), tiff...)
	app1 := append([]byte{0xFF, 0xE1, byte((len(segment) + 2) >> 8), byte(len(segment) + 2)}, segment...)
	return append(append(append([]byte{}, data[:2]...), app1...), data[2:]...)
}

func decodeJPEG(t *testing.T, data []byte) image.Image {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func reddish(c color.Color) bool {
	r, _, b, _ := c.RGBA()
	return r > b*2
}

func TestMakeThumbnail(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain.jpg")
	_ = os.WriteFile(plain, picture(t, 1600, 900, 0), 0o644)
	data, err := MakeThumbnail(plain)
	if err != nil {
		t.Fatal(err)
	}
	img := decodeJPEG(t, data)
	if b := img.Bounds(); b.Dx() != ThumbSide || b.Dy() != 180 {
		t.Fatalf("thumbnail %v, want %dx180", b, ThumbSide)
	}
	if !reddish(img.At(10, 90)) || reddish(img.At(310, 90)) {
		t.Fatal("the thumbnail is not the picture")
	}

	// Orientation 6: shown turned a quarter clockwise (the left half on top).
	turned := filepath.Join(dir, "turned.jpg")
	_ = os.WriteFile(turned, picture(t, 1600, 900, 6), 0o644)
	data, err = MakeThumbnail(turned)
	if err != nil {
		t.Fatal(err)
	}
	img = decodeJPEG(t, data)
	if b := img.Bounds(); b.Dx() != 180 || b.Dy() != ThumbSide {
		t.Fatalf("turned thumbnail %v, want 180x%d", b, ThumbSide)
	}
	if !reddish(img.At(90, 10)) || reddish(img.At(90, 310)) {
		t.Fatal("the EXIF orientation was not followed")
	}

	// Small pictures stay their size; what is not a picture has none.
	small := filepath.Join(dir, "small.jpg")
	_ = os.WriteFile(small, picture(t, 40, 30, 0), 0o644)
	if data, err = MakeThumbnail(small); err != nil || decodeJPEG(t, data).Bounds().Dx() != 40 {
		t.Fatal("a small picture was scaled", err)
	}
	text := filepath.Join(dir, "notes.jpg")
	_ = os.WriteFile(text, []byte("not a picture"), 0o644)
	if _, err := MakeThumbnail(text); err == nil {
		t.Fatal("a thumbnail of a file that is not a picture")
	}
}

// A member asks the device holding a picture for its thumbnail.
func TestThumbnailFromAnotherDevice(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := testroom.Start()
	t.Cleanup(server.Close)
	folder := t.TempDir()
	_ = os.WriteFile(filepath.Join(folder, "beach.jpg"), picture(t, 1200, 800, 0), 0o644)
	_ = os.WriteFile(filepath.Join(folder, "notes.txt"), []byte("no picture"), 0o644)
	holder := startDevice(t, ctx, server.URL, "holder", "Holder", []FolderConfig{{ID: "thumbFolder01", Name: "Pictures", Path: folder}}, "")
	time.Sleep(300 * time.Millisecond)
	asker := startDevice(t, ctx, server.URL, "asker", "Asker", nil, "")

	roots := map[string]string{}
	eventually(t, "the holder indexes its files", 10*time.Second, func() bool {
		for _, record := range holder.engine.Records("thumbFolder01") {
			roots[record.Path] = record.Root
		}
		return roots["beach.jpg"] != "" && roots["notes.txt"] != ""
	})
	var data []byte
	eventually(t, "the thumbnail arrives", 20*time.Second, func() bool {
		got, err := asker.engine.Thumbnail(ctx, "thumbFolder01", roots["beach.jpg"])
		data = got
		return err == nil
	})
	if b := decodeJPEG(t, data).Bounds(); b.Dx() != ThumbSide || b.Dy() != 213 {
		t.Fatalf("thumbnail %v", b)
	}
	if _, err := asker.engine.Thumbnail(ctx, "thumbFolder01", roots["notes.txt"]); err != ErrNoThumbnail {
		t.Fatalf("a thumbnail of a text file: %v", err)
	}
}
