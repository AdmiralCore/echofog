package shape

import mrand "math/rand/v2"

// Records is the browser record-size table of a built-in TCP profile (wire.md §9, SURV-6b): quantiles of the
// lengths of TLS records, per direction.
type Records struct {
	Up, Down []uint16
}

// RecordWindow is how many bytes of each direction are shaped.
const RecordWindow = 16384

// Piece is one TLS record the shaper asks for: Data bytes of the write and Pad bytes of PADDING frame after them.
type Piece struct {
	Data, Pad int
}

// RecordShaper cuts the writes of one direction into records of browser-like length.
type RecordShaper struct{}

// NewRecordShaper is a stub (red).
func NewRecordShaper(p *Profile, client bool, wire func(plain int) int, r *mrand.Rand) *RecordShaper {
	return nil
}

// Plan is a stub (red).
func (s *RecordShaper) Plan(n int) []Piece { return nil }
