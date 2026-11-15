// Package rewind keeps what a viewer of a stream received, for going back in it and for cutting a
// clip: a ring of RTP packets bounded by BYTES, cut into groups of pictures that begin at a key
// picture. It never decodes anything; the browser still does that, from the same packets.
package rewind

import "time"

// Kind of a stored packet.
type Kind uint8

const (
	Video Kind = iota
	Audio
)

const (
	// MaxPacket is the largest packet the ring takes: a unit of the call is far below it.
	MaxPacket = 2048
	// DefaultBudget is the byte budget of a ring when the caller gives none.
	DefaultBudget = 200 << 20
	// DefaultMinGroup is the shortest group of pictures: a source that makes a key picture of every
	// frame shortens what a group holds, it does not multiply the groups.
	DefaultMinGroup = 250 * time.Millisecond
)

// Window says what the ring holds now.
type Window struct {
	Span   time.Duration // from the oldest group to the newest packet
	Bytes  int           // payload and index
	Budget int
	Groups int
}

// Ring keeps the newest packets within a byte budget. All methods are safe for concurrent use.
type Ring struct{}

// NewRing returns a ring of at most budget bytes, the newest group excepted: it is kept whole.
func NewRing(budget int) *Ring { return &Ring{} }

// SetBudget changes the budget and drops what no longer fits.
func (r *Ring) SetBudget(n int) {}

// Append stores one packet received at at. Anything that is not a plausible RTP packet is dropped.
func (r *Ring) Append(kind Kind, pkt []byte, at time.Time) {}

// Reset forgets everything.
func (r *Ring) Reset() {}

// Window reports what the ring holds, measured to now.
func (r *Ring) Window(now time.Time) Window { return Window{} }

// SeekBefore returns a cursor at the newest group that starts at least back before now. When the
// window is shorter it starts at the oldest group and says so (short). actual is how far back the
// cursor is. A nil cursor means the ring is empty.
func (r *Ring) SeekBefore(back time.Duration, now time.Time) (c *Cursor, actual time.Duration, short bool) {
	return nil, 0, true
}

// SeekAfter returns a cursor at the oldest group that starts no earlier than back before now: what
// follows is at most back long (a clip of at most that length). ok is false when no group fits.
func (r *Ring) SeekAfter(back time.Duration, now time.Time) (c *Cursor, actual time.Duration, ok bool) {
	return nil, 0, false
}

// Cursor reads the ring forward from the start of a group.
type Cursor struct{}

// Next copies the next packet into dst (grown if needed) and returns it with its arrival time;
// false at the end of what is stored so far.
func (c *Cursor) Next(dst []byte) (pkt []byte, kind Kind, at time.Time, ok bool) {
	return nil, 0, time.Time{}, false
}

// IsKeyStart reports whether an H.264 RTP payload begins a key picture: an SPS or an IDR slice
// (single NAL, STAP-A, or the first fragment of an FU-A).
func IsKeyStart(p []byte) bool { return false }
