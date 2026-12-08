package media

import (
	"slices"
	"time"
)

const (
	// parityHold is the longest a NACK waits for the parity of the lost unit's block: no block stays open longer.
	parityHold = fecGroupAge
	// parityRecent is how long after a stream's last parity it is taken to go out with parity.
	parityRecent = time.Second
	paritySpans  = 64
)

// A NACK that goes after nackDelay is often early: the parity of a block comes after its last fragment, a frame or so
// after the first, and what it repairs was asked for already. So while a stream goes out with parity, a missing unit is
// asked for once a parity of its block came and it is missing still, or after parityHold, by when the block is closed
// and its parity lost. A stream that sends no parity is asked as before.

// paritySeen is what a stream's parities told a receiver lately.
type paritySeen struct {
	at    time.Time // when the last one came
	spans [paritySpans]struct{ first, last uint32 }
	n     int // parities noted
}

// note takes a parity that came, of a block of the units first to last.
func (s *paritySeen) note(first, last uint32, now time.Time) {
	s.spans[s.n%paritySpans] = struct{ first, last uint32 }{first, last}
	s.n++
	s.at = now
}

// active reports whether the stream goes out with parity.
func (s *paritySeen) active(now time.Time) bool {
	return s != nil && s.n > 0 && now.Sub(s.at) < parityRecent
}

// covers reports whether a parity of a block holding unit seq came.
func (s *paritySeen) covers(seq uint32) bool {
	for _, b := range s.spans[:min(s.n, paritySpans)] {
		if int32(seq-b.first) >= 0 && int32(b.last-seq) >= 0 {
			return true
		}
	}
	return false
}

// mayAsk reports whether unit seq, in a gap that showed at gapAt, may be asked for.
func (s *paritySeen) mayAsk(seq uint32, gapAt, now time.Time) bool {
	return !s.active(now) || s.covers(seq) || now.Sub(gapAt) >= parityHold
}

// gcParity forgets the streams whose parities stopped.
func (d *MediaDispatcher) gcParity(now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for id, s := range d.parity {
		if !s.active(now) {
			delete(d.parity, id)
		}
	}
}

// noteParity keeps what a parity of a watched or relayed stream covers, and asks soon for what its block is missing
// still: more than it could repair.
func (d *MediaDispatcher) noteParity(p *MediaPacket, now time.Time) {
	q, err := rsParse(p.Seq, p.FragIdx, p.FragCount, p.Payload)
	if err != nil {
		return
	}
	first, last := q.members[0].seq, q.members[len(q.members)-1].seq
	k := sourceKey{FrameVideo, p.Broadcaster, p.StreamID}
	var short []uint32
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.forgotten[p.StreamID] {
		return
	}
	s := d.parity[p.StreamID]
	if s == nil {
		if d.parity == nil {
			d.parity = make(map[string]*paritySeen)
		}
		s = &paritySeen{}
		d.parity[p.StreamID] = s
	}
	s.note(first, last, now)
	for seq := range d.missing[k] {
		if int32(seq-first) >= 0 && int32(last-seq) >= 0 {
			short = append(short, seq)
		}
	}
	if len(short) > 0 {
		slices.Sort(short)
		time.AfterFunc(nackDelay, func() { d.nackGap(k, short, now) })
	}
}
