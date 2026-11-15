package app

import (
	"context"
	"errors"
)

// The pixel wall of a group (MSG-FUN-2, docs/protocol/v2/pixelwall.md).

var (
	// ErrPixelOff reports a wall that is not set up or is switched off.
	ErrPixelOff = errors.New("app: the pixel wall is off")
	// ErrPixelBad reports a pixel or settings out of their ranges.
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

// PixelWall returns the wall of a group.
func (a *App) PixelWall(id string) (PixelWall, error) { return PixelWall{}, errors.New("not built") }

// PixelPlace places a pixel.
func (a *App) PixelPlace(ctx context.Context, id string, x, y, color int) error {
	return errors.New("not built")
}

// PixelSetup sets the wall up: who manages the group's channels.
func (a *App) PixelSetup(ctx context.Context, id string, enabled bool, width, height, intervalSecs int) error {
	return errors.New("not built")
}

// PixelHistory lists the counted pixels in timelapse order.
func (a *App) PixelHistory(id string, from, limit int) ([]PixelFrame, int, error) {
	return nil, 0, errors.New("not built")
}

// PixelExport writes the wall as a PNG at whole scale (1..16).
func (a *App) PixelExport(id string, scale int, path string) error { return errors.New("not built") }
