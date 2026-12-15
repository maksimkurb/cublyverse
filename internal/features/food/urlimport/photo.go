package urlimport

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"math"
)

// Photo bounds for stored downloads of own recipes: at most 1280 px on the
// long side, re-encoded as JPEG with the stdlib, at most 300 KB.
const (
	MaxPhotoSide   = 1280
	MaxPhotoBytes  = 300 << 10
	photoQualities = 4
)

// DownscaleJPEG decodes a raster picture (JPEG/PNG/GIF), shrinks it to at
// most MaxPhotoSide px on the long side and re-encodes it as JPEG that fits
// MaxPhotoBytes: quality drops first, then the size. An error means the webp
// (no stdlib decoder) or a corrupt picture — the import then simply skips
// that photo.
func DownscaleJPEG(data []byte) ([]byte, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode picture: %w", err)
	}
	resized := resizeTo(img, MaxPhotoSide)
	// Quality ladder first (the usual case: a big JPEG re-encodes small),
	// then progressively smaller sides until the cap holds.
	for _, side := range []int{MaxPhotoSide, 1024, 800, 640} {
		candidate := resized
		if side != MaxPhotoSide {
			candidate = resizeTo(img, side)
		}
		for _, quality := range []int{82, 72, 62, 52} {
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, candidate, &jpeg.Options{Quality: quality}); err != nil {
				return nil, fmt.Errorf("encode picture: %w", err)
			}
			if buf.Len() <= MaxPhotoBytes {
				return buf.Bytes(), nil
			}
		}
	}
	return nil, fmt.Errorf("picture does not fit %d bytes", MaxPhotoBytes)
}

// resizeTo scales img so its long side is at most side (nearest neighbour —
// good enough for a photo thumbnail the user looks at on a phone), keeping
// the aspect ratio. A picture already small enough comes back unchanged.
func resizeTo(img image.Image, side int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= side && h <= side {
		return img
	}
	scale := math.Min(float64(side)/float64(w), float64(side)/float64(h))
	nw, nh := max(1, int(float64(w)*scale)), max(1, int(float64(h)*scale))
	out := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		sy := b.Min.Y + y*h/nh
		for x := 0; x < nw; x++ {
			sx := b.Min.X + x*w/nw
			out.Set(x, y, img.At(sx, sy))
		}
	}
	return out
}
