package app_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// ---- E29-ALBUM-THUMBS-1: thumbnails in the metadata of a message (docs/protocol/v2/album.md §3) ---------------------

type thumbTag struct {
	M string `json:"m"`
	W int    `json:"w"`
	H int    `json:"h"`
	B string `json:"b"`
}

const exifSecret = "SECRET-PLACE-50.4501N"

// photo writes a JPEG of w x h with detail enough not to shrink to nothing; sideways adds an EXIF block that turns it
// and names a place.
func photo(t *testing.T, dir, name string, w, h int, sideways bool) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	seed := uint32(len(name) + 7)
	for y := range h {
		for x := range w {
			seed = seed*1664525 + 1013904223
			n := uint8(seed >> 27)
			img.SetRGBA(x, y, color.RGBA{uint8(x/5) + n, uint8(y/3) + n, uint8((x+y)/7) + n, 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	if sideways {
		tiff := []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00")
		body := append(append([]byte("Exif\x00\x00"), tiff...), exifSecret...)
		app1 := binary.BigEndian.AppendUint16([]byte{0xFF, 0xE1}, uint16(len(body)+2))
		b = append(append(append([]byte{0xFF, 0xD8}, app1...), body...), b[2:]...)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func photos(t *testing.T, n, w, h int) []string {
	dir := t.TempDir()
	out := make([]string, n)
	for i := range out {
		out[i] = photo(t, dir, fmt.Sprintf("снимок-%d.jpg", i), w, h, false)
	}
	return out
}

// checkThumb reads a thumbnail the way a receiver may and returns the bytes of the picture.
func checkThumb(t *testing.T, th thumbTag, max int) []byte {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(th.B)
	if err != nil || len(raw) == 0 || len(raw) > max {
		t.Fatalf("a thumbnail of %d bytes (%v), at most %d", len(raw), err, max)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(raw))
	if th.M != "image/jpeg" || err != nil || cfg.Width != th.W || cfg.Height != th.H || th.W < 1 || th.H < 1 || th.W > 192 || th.H > 192 {
		t.Fatalf("%q says %dx%d, the picture is %dx%d (%v)", th.M, th.W, th.H, cfg.Width, cfg.Height, err)
	}
	return raw
}

func groupThumb(t *testing.T, m convlog.Message) *thumbTag {
	t.Helper()
	if m.Metadata == "" {
		return nil
	}
	var v struct {
		Thumb *thumbTag `json:"thumb"`
	}
	if err := json.Unmarshal([]byte(m.Metadata), &v); err != nil {
		t.Fatalf("metadata %q: %v", m.Metadata, err)
	}
	return v.Thumb
}

func TestEveryPictureOfAGroupAlbumCarriesItsThumbnail(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	cancelAll(t, bob)
	if _, err := bob.app.SendGroupAlbum(ctx, id, "", "", photos(t, 3, 900, 600), "с прогулки"); err != nil {
		t.Fatal(err)
	}
	w.drain()
	got := filesIn(t, alice, gref(id, ""))
	if len(got) != 3 {
		t.Fatalf("%d file messages", len(got))
	}
	for i, m := range got {
		th := groupThumb(t, m)
		if th == nil {
			t.Fatalf("picture %d has no thumbnail: %q", i, m.Metadata)
		}
		checkThumb(t, *th, app.GroupThumbBytes)
		// the key is new: what reads the message without knowing it sees the file and the album as before
		if tag := albumTag(t, m.Metadata).Album; tag.I != i || tag.N != 3 || m.File.Thumb != "" || m.File.Name == "" {
			t.Fatalf("picture %d: %+v %+v", i, tag, m.File)
		}
	}
}

func TestASinglePictureCarriesAThumbnailAndAnythingElseDoesNot(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	cancelAll(t, bob)
	dir := t.TempDir()
	other, _ := writeTemp(t, 100)
	for _, p := range []string{photo(t, dir, "боком.jpg", 800, 500, true), other, pictures(t, 1)[0]} { // the last is no picture inside
		if _, err := bob.app.SendGroupFile(ctx, id, "", "", p); err != nil {
			t.Fatal(err)
		}
	}
	w.drain()
	got := filesIn(t, alice, gref(id, ""))
	if len(got) != 3 {
		t.Fatalf("%d file messages", len(got))
	}
	th := groupThumb(t, got[0])
	if th == nil {
		t.Fatalf("a picture without a thumbnail: %q", got[0].Metadata)
	}
	raw := checkThumb(t, *th, app.GroupThumbBytes)
	// made anew on this device: turned upright, and nothing of the original's EXIF in it
	if th.W >= th.H || bytes.Contains(raw, []byte("Exif")) || bytes.Contains(raw, []byte(exifSecret)) || bytes.Contains([]byte(got[0].Metadata), []byte(exifSecret)) {
		t.Fatalf("the thumbnail is %dx%d or carries the EXIF of the original", th.W, th.H)
	}
	for _, m := range got[1:] {
		if groupThumb(t, m) != nil {
			t.Fatalf("%s got a thumbnail", m.File.Name)
		}
	}
}

func TestTheThumbnailsOfADirectAlbumFitItsMessage(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, bob := ns[0], ns[1]
	alice.befriend(t, bob)
	bob.befriend(t, alice)
	w.drain()
	cancelAll(t, alice)
	paths := photos(t, app.MaxAlbum, 640, 480)
	paths[3] = pictures(t, 1)[0] // one that cannot be drawn keeps its place
	m, err := alice.app.SendAlbum(context.Background(), bob.nodeHex(), paths, "")
	if err != nil {
		t.Fatalf("an album of ten with thumbnails: %v", err)
	}
	w.drain()
	page, err := bob.app.ChatHistory(context.Background(), dm(alice.nodeHex()), "", 50)
	if err != nil || len(page.Messages) != 1 || page.Messages[0].Metadata != m.Metadata {
		t.Fatalf("the contact holds %d messages (%v)", len(page.Messages), err)
	}
	var v struct {
		Thumb []*thumbTag `json:"thumb"`
	}
	if err := json.Unmarshal([]byte(m.Metadata), &v); err != nil || len(v.Thumb) != app.MaxAlbum {
		t.Fatalf("%d thumbnails (%v) in %d bytes of metadata", len(v.Thumb), err, len(m.Metadata))
	}
	total := 0
	for i, th := range v.Thumb {
		if i == 3 {
			if th != nil {
				t.Fatal("a thumbnail of what is no picture")
			}
			continue
		}
		if th == nil {
			t.Fatalf("picture %d has no thumbnail", i)
		}
		total += len(checkThumb(t, *th, app.DirectThumbBytes))
	}
	if total > app.DirectThumbsTotal || len(m.Metadata) > convlog.MaxTextLen {
		t.Fatalf("%d bytes of thumbnails, %d of metadata", total, len(m.Metadata))
	}
	if tag := albumTag(t, m.Metadata).Album; len(tag.Fids) != app.MaxAlbum {
		t.Fatalf("%+v", tag)
	}
}

// A further file posted under the id of an album carries its thumbnail as the first ones did.
func TestAFurtherFileOfAnAlbumCarriesItsThumbnail(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	cancelAll(t, bob)
	if err := app.SendAlbumItemForTest(bob.app, context.Background(), id, "", photos(t, 1, 900, 600)[0], "0123456789abcdef0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	w.drain()
	got := filesIn(t, alice, gref(id, ""))
	if len(got) != 1 {
		t.Fatalf("%d file messages", len(got))
	}
	th := groupThumb(t, got[0])
	if th == nil {
		t.Fatalf("no thumbnail: %q", got[0].Metadata)
	}
	checkThumb(t, *th, app.GroupThumbBytes)
}
