package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// The pixel wall of a group (MSG-FUN-2, docs/protocol/v2/pixelwall.md): a shared canvas, one pixel per
// interval per member. The log holds it as records that are not messages; what counts is decided by every
// receiver from its own log.

var (
	// ErrPixelOff reports a wall that is not set up or is switched off.
	ErrPixelOff = errors.New("app: the pixel wall is off")
	// ErrPixelBad reports a pixel, settings or a scale out of their ranges.
	ErrPixelBad = errors.New("app: bad pixel")
	// ErrPixelWait reports a pixel placed before the interval ran out.
	ErrPixelWait = errors.New("app: wait for the next pixel")
)

// PixelWall is a group's wall as the screen draws it.
type PixelWall struct {
	Configured, Enabled bool
	Width, Height       int
	IntervalSecs        int
	Cells               []byte // Width*Height palette indexes, 255 empty
	Counted             int
	// NextAt: unix ms from which this node's account may place the next pixel (0: now).
	NextAt int64
	// CanPlace: the account may place pixels; CanSetup: it may change the settings; Closed: an archive.
	CanPlace, CanSetup, Closed bool
}

// PixelFrame is one counted pixel of the timelapse.
type PixelFrame struct {
	X, Y, Color int
	Author      string // node ID (hex) when known
	TS          int64  // ms
}

// pixelErr turns the log's refusals into the app's.
func pixelErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, convlog.ErrPixelWait):
		return ErrPixelWait
	case errors.Is(err, convlog.ErrPixelOff):
		return ErrPixelOff
	case errors.Is(err, convlog.ErrBadPixel):
		return ErrPixelBad
	}
	return rightErr(err)
}

// PixelWall returns the wall of a group.
func (a *App) PixelWall(id string) (PixelWall, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return PixelWall{}, err
	}
	l := cv.Log()
	if !l.Participant(c, l.Self()) {
		return PixelWall{}, ErrNoGroup
	}
	w := l.PixelWallOf(c)
	out := PixelWall{Configured: w.Configured, Enabled: w.Settings.Enabled, Width: w.Settings.Width, Height: w.Settings.Height,
		IntervalSecs: w.Settings.IntervalSecs, Cells: w.Cells, Counted: w.Counted, NextAt: l.PixelNextAt(c, l.Self()), Closed: l.Closed(c)}
	if !out.Closed {
		r := l.RightsIn(c, l.Self(), "")
		out.CanPlace = out.Enabled && l.MayPost(c, l.Self(), "", false, false)
		out.CanSetup = r.Manage
	}
	return out, nil
}

// PixelPlace places a pixel. A call the receivers would not count is refused here: a wall that is off, a
// pixel out of the grid, a member who may not write, a pixel before the interval ran out (ErrPixelWait; the
// wall tells when), a closed group.
func (a *App) PixelPlace(ctx context.Context, id string, x, y, color int) error {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	l := cv.Log()
	if l.Closed(c) {
		return ErrGroupClosed
	}
	if !l.MayPost(c, l.Self(), "", false, false) {
		return ErrNoRight
	}
	raw, _, err := l.AppendPixel(c, x, y, color)
	if err != nil {
		return pixelErr(err)
	}
	a.publishGroup(ctx, cv, c, raw)
	return nil
}

// PixelSetup sets the wall up (who manages the group's channels): its size, the interval, on or off.
func (a *App) PixelSetup(ctx context.Context, id string, enabled bool, width, height, intervalSecs int) error {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	l := cv.Log()
	if l.Closed(c) {
		return ErrGroupClosed
	}
	raw, _, err := l.AppendPixelSettings(c, convlog.PixelSettings{Enabled: enabled, Width: width, Height: height, IntervalSecs: intervalSecs})
	if err != nil {
		return pixelErr(err)
	}
	a.publishGroup(ctx, cv, c, raw)
	return nil
}

// PixelHistory lists the counted pixels in the order of the timelapse, from index from, at most limit, and how
// many there are in all.
func (a *App) PixelHistory(id string, from, limit int) ([]PixelFrame, int, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return nil, 0, err
	}
	l := cv.Log()
	if !l.Participant(c, l.Self()) {
		return nil, 0, ErrNoGroup
	}
	if limit > 5000 {
		limit = 5000
	}
	frames, total := l.PixelFrames(c, from, limit)
	out := make([]PixelFrame, 0, len(frames))
	for _, f := range frames {
		author, _ := a.NodeOfPeer(f.Author)
		out = append(out, PixelFrame{X: f.X, Y: f.Y, Color: f.Color, Author: author, TS: f.TS})
	}
	return out, total, nil
}

// The palette of the wall (pixelwall.md §2).
var pixelPalette = [16]color.RGBA{
	{0xFF, 0xFF, 0xFF, 255}, {0xE4, 0xE4, 0xE4, 255}, {0x88, 0x88, 0x88, 255}, {0x22, 0x22, 0x22, 255},
	{0xFF, 0xA7, 0xD1, 255}, {0xE5, 0x00, 0x00, 255}, {0xE5, 0x95, 0x00, 255}, {0xA0, 0x6A, 0x42, 255},
	{0xE5, 0xD9, 0x00, 255}, {0x94, 0xE0, 0x44, 255}, {0x02, 0xBE, 0x01, 255}, {0x00, 0xD3, 0xDD, 255},
	{0x00, 0x83, 0xC7, 255}, {0x00, 0x00, 0xEA, 255}, {0xCF, 0x6E, 0xE4, 255}, {0x82, 0x00, 0x80, 255},
}

// pixelBackground is what an empty cell is drawn as in a picture.
var pixelBackground = color.RGBA{0xF0, 0xF0, 0xF0, 255}

// PixelExport writes the wall as a PNG of width*scale by height*scale pixels (scale 1..16): the palette of the
// format, empty cells in the background colour.
func (a *App) PixelExport(id string, scale int, path string) error {
	if scale < 1 || scale > 16 {
		return ErrPixelBad
	}
	w, err := a.PixelWall(id)
	if err != nil {
		return err
	}
	if !w.Configured || w.Width <= 0 || w.Height <= 0 {
		return ErrPixelOff
	}
	pal := make(color.Palette, 0, 17)
	for _, c := range pixelPalette {
		pal = append(pal, c)
	}
	pal = append(pal, pixelBackground)
	img := image.NewPaletted(image.Rect(0, 0, w.Width*scale, w.Height*scale), pal)
	for y := 0; y < w.Height; y++ {
		for x := 0; x < w.Width; x++ {
			v := byte(16)
			if c := w.Cells[y*w.Width+x]; c < 16 {
				v = c
			}
			for dy := 0; dy < scale; dy++ {
				off := (y*scale+dy)*img.Stride + x*scale
				row := img.Pix[off : off+scale]
				for i := range row {
					row[i] = v
				}
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return err
	}
	tmp := path + ".part"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
