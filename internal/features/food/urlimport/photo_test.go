package urlimport

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestDownscaleJPEG(t *testing.T) {
	// A 2000x1000 noisy PNG: downscale must bound the side and the size.
	img := image.NewRGBA(image.Rect(0, 0, 2000, 1000))
	for y := 0; y < 1000; y += 7 {
		for x := 0; x < 2000; x += 7 {
			img.Set(x, y, color.RGBA{uint8(x % 251), uint8(y % 241), uint8((x + y) % 239), 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	out, err := DownscaleJPEG(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(out) > MaxPhotoBytes {
		t.Errorf("stored %d bytes > %d", len(out), MaxPhotoBytes)
	}
	if len(out) < 3 || out[0] != 0xFF || out[1] != 0xD8 {
		t.Error("not a JPEG")
	}
	decoded, _, err := image.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	b := decoded.Bounds()
	if b.Dx() > MaxPhotoSide || b.Dy() > MaxPhotoSide {
		t.Errorf("side %dx%d > %d", b.Dx(), b.Dy(), MaxPhotoSide)
	}
	if b.Dx() != 1280 {
		t.Errorf("width = %d, want scaled to 1280", b.Dx())
	}
}

func TestDownscaleRejectsNonRaster(t *testing.T) {
	if _, err := DownscaleJPEG([]byte("RIFF....WEBPVP8 ")); err == nil {
		t.Error("webp must be rejected (no stdlib decoder)")
	}
	if _, err := DownscaleJPEG([]byte("not a picture")); err == nil {
		t.Error("garbage must be rejected")
	}
}
