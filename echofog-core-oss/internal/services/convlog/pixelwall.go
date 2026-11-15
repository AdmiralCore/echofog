package convlog

import (
	"errors"

	"github.com/echofog/echofog-core/pkg/api/types"
)

// The pixel wall of a group (MSG-FUN-2, docs/protocol/v2/pixelwall.md): records of kind pixel that are not
// messages, and a wall that is a function of the set of events.

// KindPixel is the kind of a pixel wall record.
const KindPixel uint32 = 11

// Limits of the wall.
const (
	PixelColors      = 16
	PixelMinSide     = 8
	PixelMaxSide     = 256
	PixelMinInterval = 10
	PixelMaxInterval = 86400
	// MaxPixelCounted is how many pixels of one author count in one group.
	MaxPixelCounted = 4096
	// MaxPixelEvents is how many pixel records of one author a log keeps (counted or not), MaxPixelCfgs of them settings.
	MaxPixelEvents = 8192
	MaxPixelCfgs   = 64
	// PixelEmpty is the value of a cell nobody painted.
	PixelEmpty   = 255
	maxPixelBody = 64
	// pixelSkewMs is how far from the receiver's clock a pushed pixel may be dated.
	pixelSkewMs = 5 * 60 * 1000
)

var (
	// ErrBadPixel reports a pixel or settings out of their ranges.
	ErrBadPixel = errors.New("convlog: bad pixel")
	// ErrPixelOff reports a wall that is not set up or is switched off.
	ErrPixelOff = errors.New("convlog: no pixel wall")
	// ErrPixelWait reports a pixel placed before the interval since the last one ran out.
	ErrPixelWait = errors.New("convlog: wait for the next pixel")
)

// PixelSettings are the wall's settings.
type PixelSettings struct {
	Enabled      bool
	Width        int
	Height       int
	IntervalSecs int
}

// PixelWall is the wall as a reader shows it.
type PixelWall struct {
	// Configured: a valid setting was accepted; Settings are the latest one.
	Configured bool
	Settings   PixelSettings
	// Cells is Width*Height palette indexes, PixelEmpty for an empty cell.
	Cells []byte
	// Counted is how many pixels count (the length of the timelapse).
	Counted int
}

// PixelFrame is one counted pixel of the timelapse.
type PixelFrame struct {
	X, Y, Color int
	Author      string // peer id (hex)
	TS          int64  // ms, the author's clock
}

// AppendPixelSettings writes the wall's settings (who manages the group's channels).
func (l *Log) AppendPixelSettings(c Conv, s PixelSettings) ([]byte, EventID, error) {
	return nil, EventID{}, errors.New("not built")
}

// AppendPixel places a pixel. It refuses a pixel the receivers would not count: ErrPixelOff, ErrBadPixel,
// ErrPixelWait.
func (l *Log) AppendPixel(c Conv, x, y, color int) ([]byte, EventID, error) {
	return nil, EventID{}, errors.New("not built")
}

// PixelWallOf computes the wall of the group c from the events the log holds.
func (l *Log) PixelWallOf(c Conv) PixelWall { return PixelWall{} }

// PixelFrames lists the counted pixels in the order of the timelapse, from index from, at most limit; total
// is how many there are.
func (l *Log) PixelFrames(c Conv, from, limit int) (frames []PixelFrame, total int) { return nil, 0 }

// PixelNextAt is the time (ms) from which peer may place the next pixel; 0 when now.
func (l *Log) PixelNextAt(c Conv, peer types.PeerID) int64 { return 0 }
