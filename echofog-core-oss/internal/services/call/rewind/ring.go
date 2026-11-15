// Package rewind keeps what a viewer of a stream received, for going back in it and for cutting a
// clip: a ring of RTP packets bounded by BYTES, cut into groups of pictures that begin at a key
// picture. It never decodes anything; the browser still does that, from the same packets.
package rewind

import (
	"encoding/binary"
	"sync"
	"time"
)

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

	// chunkSize is the slab a group takes its packets from. It is small, so a group of a few packets
	// wastes little of it, and the budget counts the slabs themselves (and the index's capacity), not
	// the bytes of payload: it is the memory the ring really holds that it limits.
	chunkSize     = 16 << 10
	entrySize     = 24  // one index entry
	groupOverhead = 256 // the group itself and its slices' headers
	maxFreeChunks = 64  // slabs kept for reuse: a steady stream makes no garbage
)

// Window says what the ring holds now.
type Window struct {
	Span   time.Duration // from the oldest group to now
	Bytes  int           // the memory held: slabs and index, not only payload
	Budget int
	Groups int
}

type entry struct {
	chunk uint16
	off   uint32
	n     uint16
	at    int64 // arrival, ns
	kind  Kind
}

// group is one group of pictures: from a key picture up to the next one, audio included.
type group struct {
	start   int64
	keyTS   uint32
	chunks  [][]byte
	used    int // bytes used in the last chunk
	idx     []entry
	bytes   int
	next    *group
	dropped bool
}

// Ring keeps the newest packets within a budget of the memory it holds. All methods are safe for concurrent use.
type Ring struct {
	mu       sync.Mutex
	budget   int
	minGroup time.Duration
	head     *group // oldest
	tail     *group // newest
	groups   int
	bytes    int
	free     [][]byte
	idxHint  int
	sps, pps []byte // the last parameter sets seen, NAL units without a header
}

// NewRing returns a ring of at most budget bytes, the newest group excepted: it is kept whole.
func NewRing(budget int) *Ring { return &Ring{budget: budget, minGroup: DefaultMinGroup} }

// SetBudget changes the budget and drops what no longer fits.
func (r *Ring) SetBudget(n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.budget = n
	r.evictLocked()
}

// Reset forgets everything, the cached parameter sets included.
func (r *Ring) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for g := r.head; g != nil; g = g.next {
		g.dropped = true
		r.putChunks(g.chunks)
		g.chunks = nil
	}
	r.head, r.tail, r.groups, r.bytes = nil, nil, 0, 0
	r.sps, r.pps = nil, nil
}

// IsKeyStart reports whether an H.264 RTP payload begins a key picture: an SPS or an IDR slice
// (single NAL, STAP-A, or the first fragment of an FU-A).
func IsKeyStart(p []byte) bool {
	if len(p) < 2 {
		return false
	}
	switch t := p[0] & 0x1F; {
	case t == 5 || t == 7:
		return true
	case t == 24: // STAP-A: size-prefixed NAL units
		for i := 1; i+2 < len(p); {
			n := int(p[i])<<8 | int(p[i+1])
			if nt := p[i+2] & 0x1F; nt == 5 || nt == 7 {
				return true
			}
			i += 2 + n
		}
	case t == 28: // FU-A: start bit and the inner type
		return p[1]&0x80 != 0 && (p[1]&0x1F == 5 || p[1]&0x1F == 7)
	}
	return false
}

// payloadOf returns the RTP timestamp and the payload of a packet, or false when it is not a
// plausible RTP packet.
func payloadOf(b []byte) (ts uint32, payload []byte, ok bool) {
	if len(b) < 13 || len(b) > MaxPacket || b[0]>>6 != 2 {
		return 0, nil, false
	}
	off, end := 12+4*int(b[0]&0x0F), len(b)
	if b[0]&0x10 != 0 { // header extension
		if off+4 > end {
			return 0, nil, false
		}
		off += 4 + 4*int(binary.BigEndian.Uint16(b[off+2:]))
	}
	if b[0]&0x20 != 0 { // padding
		end -= int(b[end-1])
	}
	if off >= end {
		return 0, nil, false
	}
	return binary.BigEndian.Uint32(b[4:8]), b[off:end], true
}

// paramSets pulls SPS and PPS out of a payload (single NAL or STAP-A): copies, without headers.
func paramSets(p []byte) (sps, pps []byte) {
	switch t := p[0] & 0x1F; {
	case t == 7:
		sps = p
	case t == 8:
		pps = p
	case t == 24:
		for i := 1; i+2 < len(p); {
			n := int(p[i])<<8 | int(p[i+1])
			if i+2+n > len(p) {
				break
			}
			switch p[i+2] & 0x1F {
			case 7:
				sps = p[i+2 : i+2+n]
			case 8:
				pps = p[i+2 : i+2+n]
			}
			i += 2 + n
		}
	}
	return sps, pps
}

// Append stores one packet received at at. Anything that is not a plausible RTP packet is dropped.
func (r *Ring) Append(kind Kind, pkt []byte, at time.Time) {
	ts, payload, ok := payloadOf(pkt)
	if !ok {
		return
	}
	ns := at.UnixNano()
	r.mu.Lock()
	defer r.mu.Unlock()
	if kind == Video {
		if sps, pps := paramSets(payload); sps != nil || pps != nil {
			if sps != nil {
				r.sps = append(r.sps[:0], sps...)
			}
			if pps != nil {
				r.pps = append(r.pps[:0], pps...)
			}
		}
		if IsKeyStart(payload) && (r.tail == nil || (ts != r.tail.keyTS && ns-r.tail.start >= int64(r.minGroup))) {
			r.startGroupLocked(ns, ts, pkt, payload)
		}
	}
	if r.tail == nil {
		return // nothing can be replayed before the first key picture
	}
	r.storeLocked(r.tail, kind, pkt, ns)
	r.evictLocked()
}

// startGroupLocked opens a group at a key picture. When it opens at an IDR with no parameter sets
// before it, the cached ones are written first: a decoder started there needs them.
func (r *Ring) startGroupLocked(ns int64, ts uint32, pkt, payload []byte) {
	g := &group{start: ns, keyTS: ts, bytes: groupOverhead}
	r.bytes += groupOverhead
	if r.idxHint > 0 {
		g.idx = make([]entry, 0, r.idxHint)
		g.bytes += r.idxHint * entrySize
		r.bytes += r.idxHint * entrySize
	}
	if r.tail != nil {
		r.idxHint = len(r.tail.idx) + len(r.tail.idx)/8
		r.tail.next = g
	} else {
		r.head = g
	}
	r.tail = g
	r.groups++
	if payload[0]&0x1F == 7 || (payload[0]&0x1F == 24 && hasType(payload, 7)) {
		return
	}
	for _, nal := range [][]byte{r.sps, r.pps} {
		if len(nal) == 0 {
			continue
		}
		syn := make([]byte, 12+len(nal))
		copy(syn, pkt[:12])
		syn[0] &^= 0x3F // no CSRC, extension or padding in the copy
		syn[1] &^= 0x80 // not the end of a picture
		copy(syn[12:], nal)
		r.storeLocked(g, Video, syn, ns)
	}
}

func hasType(p []byte, want byte) bool {
	for i := 1; i+2 < len(p); {
		n := int(p[i])<<8 | int(p[i+1])
		if p[i+2]&0x1F == want {
			return true
		}
		i += 2 + n
	}
	return false
}

func (r *Ring) storeLocked(g *group, kind Kind, pkt []byte, ns int64) {
	if len(g.chunks) == 0 || g.used+len(pkt) > chunkSize {
		g.chunks = append(g.chunks, r.getChunk())
		g.used = 0
		g.bytes += chunkSize
		r.bytes += chunkSize
	}
	c := len(g.chunks) - 1
	copy(g.chunks[c][g.used:], pkt)
	oldCap := cap(g.idx)
	g.idx = append(g.idx, entry{chunk: uint16(c), off: uint32(g.used), n: uint16(len(pkt)), at: ns, kind: kind})
	g.used += len(pkt)
	if grew := (cap(g.idx) - oldCap) * entrySize; grew > 0 {
		g.bytes += grew
		r.bytes += grew
	}
}

func (r *Ring) evictLocked() {
	for r.bytes > r.budget && r.head != nil && r.head != r.tail {
		g := r.head
		r.head = g.next
		g.dropped = true
		r.putChunks(g.chunks)
		g.chunks = nil
		r.bytes -= g.bytes
		r.groups--
	}
}

func (r *Ring) getChunk() []byte {
	if n := len(r.free); n > 0 {
		c := r.free[n-1]
		r.free = r.free[:n-1]
		return c
	}
	return make([]byte, chunkSize)
}

func (r *Ring) putChunks(cs [][]byte) {
	for _, c := range cs {
		if len(r.free) < maxFreeChunks {
			r.free = append(r.free, c)
		}
	}
}

// Window reports what the ring holds, measured to now.
func (r *Ring) Window(now time.Time) Window {
	r.mu.Lock()
	defer r.mu.Unlock()
	w := Window{Budget: r.budget, Bytes: r.bytes, Groups: r.groups}
	if r.head != nil {
		w.Span = max(0, time.Duration(now.UnixNano()-r.head.start))
	}
	return w
}

// SeekBefore returns a cursor at the newest group that starts at least back before now. When the
// window is shorter it starts at the oldest group and says so (short). actual is how far back the
// cursor is. A nil cursor means the ring is empty.
func (r *Ring) SeekBefore(back time.Duration, now time.Time) (c *Cursor, actual time.Duration, short bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.head == nil {
		return nil, 0, true
	}
	target := now.UnixNano() - int64(back)
	pick := r.head
	for g := r.head; g != nil && g.start <= target; g = g.next {
		pick = g
	}
	return &Cursor{r: r, g: pick}, max(0, time.Duration(now.UnixNano()-pick.start)), pick.start > target
}

// SeekAfter returns a cursor at the oldest group that starts no earlier than back before now: what
// follows is at most back long (a clip of at most that length). ok is false when no group fits.
func (r *Ring) SeekAfter(back time.Duration, now time.Time) (c *Cursor, actual time.Duration, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	target := now.UnixNano() - int64(back)
	for g := r.head; g != nil; g = g.next {
		if g.start >= target {
			return &Cursor{r: r, g: g}, max(0, time.Duration(now.UnixNano()-g.start)), true
		}
	}
	return nil, 0, false
}

// Cursor reads the ring forward from the start of a group.
type Cursor struct {
	r *Ring
	g *group
	i int
}

// Next copies the next packet into dst (grown if needed) and returns it with its arrival time;
// false at the end of what is stored so far, or when the group under the cursor was dropped for
// the budget (the cursor was overtaken).
func (c *Cursor) Next(dst []byte) (pkt []byte, kind Kind, at time.Time, ok bool) {
	c.r.mu.Lock()
	defer c.r.mu.Unlock()
	for c.g != nil && !c.g.dropped && c.i >= len(c.g.idx) {
		if c.g.next == nil {
			return nil, 0, time.Time{}, false
		}
		c.g, c.i = c.g.next, 0
	}
	if c.g == nil || c.g.dropped {
		return nil, 0, time.Time{}, false
	}
	e := c.g.idx[c.i]
	c.i++
	dst = append(dst[:0], c.g.chunks[e.chunk][e.off:int(e.off)+int(e.n)]...)
	return dst, e.kind, time.Unix(0, e.at), true
}

// Dropped reports that the group under the cursor was dropped for the budget (or by Reset): the
// cursor will not read any more and the caller has to seek again.
func (c *Cursor) Dropped() bool {
	c.r.mu.Lock()
	defer c.r.mu.Unlock()
	return c.g == nil || c.g.dropped
}
