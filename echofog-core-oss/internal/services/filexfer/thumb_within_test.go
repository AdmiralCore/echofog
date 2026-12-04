package filexfer

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func writePNG(t *testing.T, w, h int) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "p.png")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// A picture of more than 24 million pixels gets no thumbnail: decoding it would hold too much in memory.
func TestAHugePictureGetsNoThumbnail(t *testing.T) {
	if _, _, _, ok := ThumbnailWithin(writePNG(t, 6000, 4000), 3<<10); !ok {
		t.Fatal("24 million pixels is still drawn")
	}
	if _, _, _, ok := Thumbnail(writePNG(t, 6001, 4000)); ok {
		t.Fatal("more than 24 million pixels was decoded")
	}
}

// The caller says how many bytes the thumbnail may take.
func TestAThumbnailStaysWithinTheBytesAsked(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 600, 400))
	seed := uint32(1)
	for i := range img.Pix {
		seed = seed*1664525 + 1013904223
		img.Pix[i] = uint8(i/2400) + uint8(seed>>27)
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "p.png")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, max := range []int{6 << 10, 3 << 10, 1100} {
		b64, w, h, ok := ThumbnailWithin(p, max)
		raw, _ := base64.StdEncoding.DecodeString(b64)
		if !ok || len(raw) > max || w > 192 || h > 192 {
			t.Fatalf("within %d: ok %v, %d bytes, %dx%d", max, ok, len(raw), w, h)
		}
	}
}
