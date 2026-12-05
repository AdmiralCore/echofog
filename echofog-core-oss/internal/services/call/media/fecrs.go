package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"sync"
	"time"
)

// Reed-Solomon parity for stream video: a block is the video fragments of one frame of one layer class, and as many of
// them as there are parities may be lost and are rebuilt at once (fec.go).
//
// A parity is a media packet of kind FrameVideoRS: seq is the block's first unit, the fragment index the parity's
// number j, the fragment count the block's number of parities. Its payload:
//
//	[class:1][r:1] r × [Δseq:1][units:1][frags per unit:1]  shard
//
// The runs name the block's units: units of that many fragments each, from seq+Δseq on, every fragment of each. A data
// shard is [ts:4][len:2][ciphertext] of a fragment, padded with zeros to the longest of the block. The arithmetic is in
// GF(256) with the polynomial 0x11D, and parity j weighs data shard i by 1/(j xor (128+i)): every square part of that
// Cauchy matrix has an inverse, so any k of the k data and m parity shards give the data back.

// FrameVideoRS is a Reed-Solomon parity of a block of a stream's video fragments. Older nodes drop it as malformed,
// which only costs them the repair. (0x05 and 0x06 were XOR parities; nothing sends or reads them.)
const FrameVideoRS FrameKind = 0x07

const (
	rsMaxData   = 48  // data fragments of a block
	rsMaxParity = 16  // parities of a block: the fragment count byte holds no more
	rsMaxRuns   = 7   // runs of a block: with them a parity fits what fecReserve leaves free
	rsMaxSpan   = 255 // a run starts at most this many units after the first
	rsHeader    = 2   // class, number of runs
	rsRunLen    = 3
)

var (
	errBadRS   = errors.New("malformed Reed-Solomon parity")
	errRSBlock = errors.New("fragments do not make a Reed-Solomon block")
)

// rsMul is the multiplication table of GF(256), rsInverse its inverses.
var rsMul, rsInverse = func() (mul *[256][256]byte, inv *[256]byte) {
	var exp [510]byte
	var log [256]int
	x := 1
	for i := range 255 {
		exp[i], exp[i+255], log[x] = byte(x), byte(x), i
		if x <<= 1; x&0x100 != 0 {
			x ^= 0x11d
		}
	}
	mul, inv = new([256][256]byte), new([256]byte)
	for a := 1; a < 256; a++ {
		inv[a] = exp[255-log[a]]
		for b := 1; b < 256; b++ {
			mul[a][b] = exp[log[a]+log[b]]
		}
	}
	return mul, inv
}()

// rsCoef is the weight of data shard i in parity j.
func rsCoef(j uint8, i int) byte { return rsInverse[j^byte(128+i)] }

// rsAddMul adds c times src into dst; src may be shorter, as if padded with zeros.
func rsAddMul(dst, src []byte, c byte) {
	t := &rsMul[c]
	for i, b := range src {
		dst[i] ^= t[b]
	}
}

// rsShard is the data shard of a fragment, not yet padded.
func rsShard(f fecFrag) []byte {
	b := make([]byte, fecFragHeader+len(f.chunk))
	binary.BigEndian.PutUint32(b[0:4], f.ts)
	binary.BigEndian.PutUint16(b[4:6], uint16(len(f.chunk)))
	copy(b[fecFragHeader:], f.chunk)
	return b
}

type rsRun struct{ delta, units, frags uint8 }

// rsRuns names the units of members, which must be whole units in the order of their seqs and fragments. ok is false
// when they are not, or are more than a block holds, or take more runs or span more units than a parity can say.
func rsRuns(members []fecRef) (runs []rsRun, ok bool) {
	if len(members) == 0 || len(members) > rsMaxData {
		return nil, false
	}
	next := uint32(0) // the first delta the next unit may have
	for i := 0; i < len(members); {
		u := members[i]
		d, n := u.seq-members[0].seq, int(u.count)
		if d < next || d > rsMaxSpan || n == 0 || n > MaxFragments || i+n > len(members) {
			return nil, false
		}
		for f := range n {
			if members[i+f] != (fecRef{u.seq, uint8(f), u.count}) {
				return nil, false
			}
		}
		if last := len(runs) - 1; last >= 0 && d == next && runs[last].frags == u.count {
			runs[last].units++
		} else {
			runs = append(runs, rsRun{uint8(d), 1, u.count})
		}
		next, i = d+1, i+n
	}
	return runs, len(runs) <= rsMaxRuns
}

// rsEncode makes the payloads of the m parities of a block.
func rsEncode(class uint8, members []fecRef, frags []fecFrag, m int) ([][]byte, error) {
	runs, ok := rsRuns(members)
	if !ok || len(frags) != len(members) || m < 1 || m > rsMaxParity || class >= fecClasses {
		return nil, errRSBlock
	}
	size := 0
	for _, f := range frags {
		size = max(size, fecFragHeader+len(f.chunk))
	}
	head := rsHeader + rsRunLen*len(runs)
	out := make([][]byte, m)
	for j := range out {
		p := make([]byte, head+size)
		p[0], p[1] = class, byte(len(runs))
		for i, r := range runs {
			copy(p[rsHeader+rsRunLen*i:], []byte{r.delta, r.units, r.frags})
		}
		out[j] = p
	}
	for i, f := range frags {
		shard := rsShard(f)
		for j := range out {
			rsAddMul(out[j][head:], shard, rsCoef(uint8(j), i))
		}
	}
	return out, nil
}

// rsParity is a parsed parity: its number, the block it belongs to and its shard.
type rsParity struct {
	class   uint8
	j, m    uint8
	members []fecRef
	shard   []byte
}

// rsParse reads parity j of m of the block that starts at unit first.
func rsParse(first uint32, j, m uint8, payload []byte) (*rsParity, error) {
	if m == 0 || m > rsMaxParity || j >= m || len(payload) < rsHeader {
		return nil, errBadRS
	}
	class, n := payload[0], int(payload[1])
	head := rsHeader + rsRunLen*n
	if class >= fecClasses || n == 0 || n > rsMaxRuns || len(payload) <= head+fecFragHeader {
		return nil, errBadRS
	}
	p := &rsParity{class: class, j: j, m: m}
	next := 0
	for i := range n {
		r := payload[rsHeader+rsRunLen*i:]
		d, units, frags := int(r[0]), int(r[1]), int(r[2])
		if (i == 0 && d != 0) || d < next || units == 0 || frags == 0 || frags > MaxFragments ||
			len(p.members)+units*frags > rsMaxData {
			return nil, errBadRS
		}
		for u := range units {
			for f := range frags {
				p.members = append(p.members, fecRef{first + uint32(d+u), uint8(f), uint8(frags)})
			}
		}
		next = d + units
	}
	p.shard = bytes.Clone(payload[head:])
	return p, nil
}

// rsRecover rebuilds the missing fragments of a block: have holds those that came, nil for the rest, and parities are
// of this block. The fragments come back by their place in members. done is false while more are missing than there
// are parities; a block whose fragments and parities disagree is given up: nothing, and done.
func rsRecover(members []fecRef, have []*fecFrag, parities []*rsParity) (rebuilt map[int]fecFrag, done bool) {
	var gone []int
	for i := range members {
		if have[i] == nil {
			gone = append(gone, i)
		}
	}
	if len(gone) == 0 {
		return nil, true
	}
	if len(gone) > len(parities) {
		return nil, false
	}
	use := parities[:len(gone)]
	size := len(use[0].shard)
	// what each parity holds of the missing shards alone (rhs), and their weights there (a)
	rhs, a := make([][]byte, len(use)), make([][]byte, len(use))
	for r, p := range use {
		if len(p.shard) != size {
			return nil, true
		}
		rhs[r], a[r] = bytes.Clone(p.shard), make([]byte, len(gone))
		for c, i := range gone {
			a[r][c] = rsCoef(p.j, i)
		}
	}
	for i, f := range have {
		if f == nil {
			continue
		}
		if fecFragHeader+len(f.chunk) > size {
			return nil, true
		}
		shard := rsShard(*f)
		for r, p := range use {
			rsAddMul(rhs[r], shard, rsCoef(p.j, i))
		}
	}
	// Gauss-Jordan: the right sides become the missing shards
	for c := range gone {
		pivot := c
		for pivot < len(use) && a[pivot][c] == 0 {
			pivot++
		}
		if pivot == len(use) {
			return nil, true // one parity twice
		}
		a[c], a[pivot], rhs[c], rhs[pivot] = a[pivot], a[c], rhs[pivot], rhs[c]
		k := &rsMul[rsInverse[a[c][c]]]
		for x, v := range a[c] {
			a[c][x] = k[v]
		}
		for x, v := range rhs[c] {
			rhs[c][x] = k[v]
		}
		for r := range use {
			if f := a[r][c]; r != c && f != 0 {
				rsAddMul(a[r], a[c], f)
				rsAddMul(rhs[r], rhs[c], f)
			}
		}
	}
	rebuilt = make(map[int]fecFrag, len(gone))
	for c, i := range gone {
		n := int(binary.BigEndian.Uint16(rhs[c][4:6]))
		if n == 0 || fecFragHeader+n > size {
			return nil, true
		}
		rebuilt[i] = fecFrag{binary.BigEndian.Uint32(rhs[c][0:4]), rhs[c][fecFragHeader : fecFragHeader+n]}
	}
	return rebuilt, true
}

// rsCount is how many parities a block of k fragments gets at the share of parity asked: none at none, else at least
// one.
func rsCount(k int, share float64) int {
	if share <= 0 {
		return 0
	}
	return min(max(int(math.Ceil(float64(k)*share-1e-9)), 1), rsMaxParity)
}

// rsOut is a parity a broadcaster has to send.
type rsOut struct {
	streamID string
	first    uint32
	j, m     uint8
	class    uint8
	layered  bool
	payload  []byte
}

// rsOpen is a block a broadcaster is filling.
type rsOpen struct {
	members []fecRef
	frags   []fecFrag
	ts      uint32 // the RTP time of its frame
	start   time.Time
}

// rsSender builds the blocks of local streams, one open per stream and layer class.
type rsSender struct {
	mu      sync.Mutex
	blocks  map[fecKey]*rsOpen
	layered map[string]bool
	shares  map[string]float64 // the share set for a stream, instead of the one asked with
}

func newRSSender() *rsSender {
	return &rsSender{blocks: map[fecKey]*rsOpen{}, layered: map[string]bool{}, shares: map[string]float64{}}
}

func (s *rsSender) setShare(streamID string, share float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shares[streamID] = share
}

// share is the share set for a stream, def with none.
func (s *rsSender) share(streamID string, def float64) float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shareLocked(streamID, def)
}

func (s *rsSender) shareLocked(streamID string, def float64) float64 {
	if v, ok := s.shares[streamID]; ok {
		return v
	}
	return def
}

func (s *rsSender) forget(streamID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.shares, streamID)
}

// closeLocked ends a block and returns its parities at share.
func (s *rsSender) closeLocked(k fecKey, share float64) (out []rsOut) {
	b := s.blocks[k]
	delete(s.blocks, k)
	if b == nil {
		return nil
	}
	m := rsCount(len(b.members), s.shareLocked(k.streamID, share))
	if m == 0 {
		return nil
	}
	payloads, err := rsEncode(k.class, b.members, b.frags, m)
	if err != nil {
		return nil
	}
	for j, p := range payloads {
		out = append(out, rsOut{k.streamID, b.members[0].seq, uint8(j), uint8(m), k.class, s.layered[k.streamID], p})
	}
	return out
}

// add takes the wire fragments of a new unit of a stream, and its plaintext RTP packet, and returns the parities to
// send now, share of each block's fragments: of a block this unit ended, by the end of its frame or by its size, and
// of the one before it when the unit could not join that. A unit is never split between blocks.
func (s *rsSender) add(streamID string, seq uint32, wire [][]byte, rtp []byte, share float64, now time.Time) []rsOut {
	if len(wire) == 0 || len(wire) > MaxFragments {
		return nil
	}
	refs := make([]fecRef, len(wire))
	frags := make([]fecFrag, len(wire))
	for i, w := range wire {
		p, err := Decode(w)
		if err != nil {
			return nil
		}
		refs[i] = fecRef{seq, uint8(i), uint8(len(wire))}
		frags[i] = fecFrag{p.Timestamp, p.Payload}
	}
	var ts uint32
	if len(rtp) >= 12 {
		ts = binary.BigEndian.Uint32(rtp[4:8])
	}
	class, layered := fecClassOf(rtp)
	k := fecKey{streamID, class}

	s.mu.Lock()
	defer s.mu.Unlock()
	if layered {
		s.layered[streamID] = true
	}
	var out []rsOut
	if b := s.blocks[k]; b != nil {
		_, fits := rsRuns(append(b.members[:len(b.members):len(b.members)], refs...))
		if !fits || b.ts != ts || now.Sub(b.start) > fecGroupAge {
			out = s.closeLocked(k, share)
		}
	}
	b := s.blocks[k]
	if b == nil {
		b = &rsOpen{ts: ts, start: now}
		s.blocks[k] = b
	}
	b.members = append(b.members, refs...)
	b.frags = append(b.frags, frags...)
	if rtpMarker(rtp) || len(b.members) >= rsMaxData {
		out = append(out, s.closeLocked(k, share)...)
	}
	return out
}

// flush ends the blocks left open longer than fecGroupAge (a stream that went quiet) and returns their parities.
func (s *rsSender) flush(share float64, now time.Time) (out []rsOut) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, b := range s.blocks {
		if now.Sub(b.start) > fecGroupAge {
			out = append(out, s.closeLocked(k, share)...)
		}
	}
	open := map[string]bool{}
	for k := range s.blocks {
		open[k.streamID] = true
	}
	for id := range s.layered {
		if !open[id] {
			delete(s.layered, id)
		}
	}
	return out
}
