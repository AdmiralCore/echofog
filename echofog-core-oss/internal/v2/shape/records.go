package shape

import (
	mrand "math/rand/v2"
	"sort"
)

// Records is the browser record-size table of a built-in TCP profile (wire.md §9, SURV-6b): 64 quantiles of the
// lengths of TLS records (the record's payload length, tag and content type included), one table per direction.
// The tables are statistics of Chrome 157 over HTTP/2: the application records of the first 16 KB of each
// direction, after the handshake, all workload classes pooled. They are part of the built-in profile, never of
// a card.
type Records struct {
	Up, Down []uint16
}

// RecordWindow is how many bytes of each direction are shaped.
const RecordWindow = 16384

// maxRecordPad is the most one record is topped up with: a record that is long in the browser's table because it
// carried a lot of data is not made long out of nothing, it follows the data (a small write is not padded to
// 10 KB; a probe budget of 12 KB would not survive that, routepolicy.ProbeBytes).
const maxRecordPad = 1460

// maxRecordPlain is the most plaintext one TLS record carries (RFC 8446 §5.1).
const maxRecordPlain = 1 << 14

// Piece is one TLS record the shaper asks for: Data bytes of the write and then Pad bytes of PADDING frame.
type Piece struct {
	Data, Pad int
}

// RecordShaper cuts the writes of one direction into records of browser-like length. It is not safe for
// concurrent use: one writer goroutine owns it.
type RecordShaper struct {
	table []uint16
	wire  func(plain int) int
	r     *mrand.Rand
	left  int
}

// NewRecordShaper returns the shaper of one direction of a profile, or nil when the profile has no record table.
// client says which table: the client's writes go up. wire is the length of the record the border sees for a write
// of plain bytes (plain + 17 on a TLS 1.3 stream; the framing of a WebSocket under it on ws2); nil means the plain
// TLS 1.3 stream. A nil r uses the package-level generator.
func NewRecordShaper(p *Profile, client bool, wire func(plain int) int, r *mrand.Rand) *RecordShaper {
	if p == nil || p.Records == nil {
		return nil
	}
	tab := p.Records.Down
	if client {
		tab = p.Records.Up
	}
	if len(tab) == 0 {
		return nil
	}
	if wire == nil {
		wire = func(plain int) int { return plain + 17 }
	}
	return &RecordShaper{table: tab, wire: wire, r: r, left: RecordWindow}
}

func (s *RecordShaper) draw() int {
	n := len(s.table)
	if s.r != nil {
		return int(s.table[s.r.IntN(n)])
	}
	return int(s.table[mrand.IntN(n)])
}

// plainFor is the largest plaintext whose record is no longer than target (at least 1 byte, at most one record).
func (s *RecordShaper) plainFor(target int) int {
	hi := min(target, maxRecordPlain)
	i := sort.Search(hi, func(i int) bool { return s.wire(i+1) > target })
	return max(1, min(i, maxRecordPlain))
}

// Plan cuts a write of n bytes (whole frames) into the records to send, or returns nil once the window of this
// direction is used up: the caller then writes the bytes as they are. Every piece but the last carries Data bytes
// and no padding; the last may be topped up with a PADDING frame of Pad bytes (at least 3) up to the drawn length.
func (s *RecordShaper) Plan(n int) []Piece {
	if s == nil || s.left <= 0 || n <= 0 {
		return nil
	}
	var out []Piece
	for rest := n; rest > 0 && s.left > 0; {
		p := s.plainFor(s.draw())
		if rest >= p {
			out = append(out, Piece{Data: p})
			rest -= p
			s.left -= p
			continue
		}
		pc := Piece{Data: rest}
		if gap := p - rest; gap >= 3 && gap <= maxRecordPad {
			pc.Pad = gap
		}
		out = append(out, pc)
		s.left -= pc.Data + pc.Pad
		rest = 0
	}
	// the window ended inside a write: what is left goes out as it is
	sum := 0
	for _, pc := range out {
		sum += pc.Data
	}
	if sum < n {
		out = append(out, Piece{Data: n - sum})
	}
	return out
}
