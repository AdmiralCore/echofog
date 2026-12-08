package media

import (
	"bytes"
	"encoding/hex"
	"math/bits"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rsBlockOf makes k single-fragment units starting at seq first, with chunks of differing lengths.
func rsBlockOf(r *rand.Rand, first uint32, k int) (members []fecRef, frags []fecFrag) {
	for i := range k {
		chunk := make([]byte, 20+r.Intn(60))
		r.Read(chunk)
		members = append(members, fecRef{seq: first + uint32(i), count: 1})
		frags = append(frags, fecFrag{r.Uint32(), chunk})
	}
	return members, frags
}

func rsParities(t *testing.T, first uint32, payloads [][]byte) (out []*rsParity) {
	for j, p := range payloads {
		q, err := rsParse(first, uint8(j), uint8(len(payloads)), p)
		require.NoError(t, err)
		out = append(out, q)
	}
	return out
}

// The bytes on the wire: GF(256) with 0x11D, the parity j of data shard i weighted 1/(j xor (128+i)), the shards
// [ts:4][len:2][chunk] padded to the longest. Worked out apart from this code.
func TestRSGoldenBytes(t *testing.T) {
	members := []fecRef{{seq: 100, idx: 0, count: 1}, {seq: 101, idx: 0, count: 2}, {seq: 101, idx: 1, count: 2}}
	frags := []fecFrag{{0x01020304, []byte{0xaa, 0xbb, 0xcc}}, {0x05060708, []byte{0x11}}, {0x05060708, []byte{0x22, 0x33}}}
	got, err := rsEncode(2, members, frags, 2)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "02020001010101021d32dc97002613bb3b", hex.EncodeToString(got[0]))
	assert.Equal(t, "02020001010101024abcee7d00dd3e2526", hex.EncodeToString(got[1]))
}

// Every set of losses among the data and the parity of a block of up to 8 fragments: as long as no more data is
// missing than parity arrived, all of it comes back as it was; otherwise nothing does.
func TestRSEverySetOfErasures(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for k := 1; k <= 8; k++ {
		for m := 1; m <= min(k+1, 6); m++ {
			members, frags := rsBlockOf(r, 7, k)
			payloads, err := rsEncode(0, members, frags, m)
			require.NoError(t, err)
			all := rsParities(t, 7, payloads)
			for lost := 0; lost < 1<<(k+m); lost++ {
				have := make([]*fecFrag, k)
				for i := range k {
					if lost&(1<<i) == 0 {
						have[i] = &frags[i]
					}
				}
				var got []*rsParity
				for j := range m {
					if lost&(1<<(k+j)) == 0 {
						got = append(got, all[j])
					}
				}
				gone := bits.OnesCount(uint(lost) & (1<<k - 1))
				rebuilt, ok := rsRecover(members, have, got)
				if gone == 0 || gone > len(got) {
					if len(rebuilt) != 0 || ok != (gone == 0) {
						t.Fatalf("k=%d m=%d lost %b: rebuilt %d, ok %v", k, m, lost, len(rebuilt), ok)
					}
					continue
				}
				if !ok || len(rebuilt) != gone {
					t.Fatalf("k=%d m=%d lost %b: rebuilt %d of %d, ok %v", k, m, lost, len(rebuilt), gone, ok)
				}
				for i, f := range rebuilt {
					if have[i] != nil || f.ts != frags[i].ts || !bytes.Equal(f.chunk, frags[i].chunk) {
						t.Fatalf("k=%d m=%d lost %b: fragment %d came back wrong", k, m, lost, i)
					}
				}
			}
		}
	}
}

func TestRSLargestBlock(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	members, frags := rsBlockOf(r, 1<<32-20, rsMaxData) // the seqs wrap
	payloads, err := rsEncode(1, members, frags, rsMaxParity)
	require.NoError(t, err)
	all := rsParities(t, members[0].seq, payloads)
	for range 50 {
		have := make([]*fecFrag, rsMaxData)
		for i := range have {
			have[i] = &frags[i]
		}
		gone := r.Perm(rsMaxData)[:rsMaxParity]
		for _, i := range gone {
			have[i] = nil
		}
		rebuilt, ok := rsRecover(members, have, all)
		require.True(t, ok)
		require.Len(t, rebuilt, rsMaxParity)
		for _, i := range gone {
			require.Equal(t, frags[i].chunk, rebuilt[i].chunk)
		}
	}
}

// Runs name units that are not neighbours and units of several fragments; the members survive the round trip.
func TestRSLayoutRoundTrip(t *testing.T) {
	var members []fecRef
	var frags []fecFrag
	for _, u := range []struct{ seq, n int }{{10, 1}, {11, 1}, {14, 3}, {15, 3}, {200, 2}, {265, 1}} {
		for i := range u.n {
			members = append(members, fecRef{seq: uint32(u.seq), idx: uint8(i), count: uint8(u.n)})
			frags = append(frags, fecFrag{9, []byte{byte(u.seq), byte(i)}})
		}
	}
	payloads, err := rsEncode(2, members, frags, 3)
	require.NoError(t, err)
	q, err := rsParse(10, 2, 3, payloads[2])
	require.NoError(t, err)
	assert.Equal(t, members, q.members)
	assert.Equal(t, []byte{2, 4, 0, 2, 1, 4, 2, 3, 190, 1, 2, 255, 1, 1}, payloads[2][:14], "class, runs, [delta units frags]")
	assert.Equal(t, uint8(2), q.class)
}

func TestRSEncodeRefuses(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	members, frags := rsBlockOf(r, 1, rsMaxData+1)
	for name, c := range map[string]struct {
		members []fecRef
		m       int
	}{
		"too many fragments": {members, 1},
		"no parity":          {members[:3], 0},
		"too much parity":    {members[:3], rsMaxParity + 1},
		"nothing":            {nil, 1},
		"half a unit":        {[]fecRef{{seq: 1, idx: 0, count: 2}}, 1},
		"eight runs":         {[]fecRef{{1, 0, 1}, {3, 0, 1}, {5, 0, 1}, {7, 0, 1}, {9, 0, 1}, {11, 0, 1}, {13, 0, 1}, {15, 0, 1}}, 1},
		"too far apart":      {[]fecRef{{1, 0, 1}, {257, 0, 1}}, 1},
	} {
		_, err := rsEncode(0, c.members, frags[:len(c.members)], c.m)
		assert.Error(t, err, name)
	}
}

func TestRSParseRefuses(t *testing.T) {
	ok := []byte{0, 1, 0, 2, 1, 0, 0, 0, 0, 0, 0, 0}
	_, err := rsParse(1, 0, 1, ok)
	require.NoError(t, err)
	mut := func(i int, v byte) []byte { b := bytes.Clone(ok); b[i] = v; return b }
	two := func(d byte) []byte { return []byte{0, 2, 0, 2, 1, d, 1, 1, 0, 0, 0, 0, 0, 0, 0} }
	_, err = rsParse(1, 0, 1, two(2))
	require.NoError(t, err)
	for name, b := range map[string][]byte{
		"empty": nil, "class": mut(0, 3), "no runs": mut(1, 0), "eight runs": append([]byte{0, 8}, make([]byte, 40)...),
		"first run not at the first unit": mut(2, 1), "no units": mut(3, 0), "no fragments": mut(4, 0),
		"seventeen fragments": mut(4, 17), "49 fragments": mut(3, 49), "overlapping runs": two(1),
		"cut in the runs": ok[:4], "no room for a fragment": ok[:len(ok)-1],
	} {
		_, err := rsParse(1, 0, 1, b)
		assert.Error(t, err, name)
	}
	for _, jm := range [][2]uint8{{1, 1}, {0, 0}, {0, 17}} {
		_, err := rsParse(1, jm[0], jm[1], ok)
		assert.Error(t, err, "parity %d of %d", jm[0], jm[1])
	}
}

// A fragment the parity cannot have covered, and a parity that is garbage, rebuild nothing wrong silently.
func TestRSRecoverRefusesWhatDisagrees(t *testing.T) {
	r := rand.New(rand.NewSource(4))
	members, frags := rsBlockOf(r, 1, 4)
	payloads, err := rsEncode(0, members, frags, 2)
	require.NoError(t, err)
	all := rsParities(t, 1, payloads)
	long := fecFrag{1, make([]byte, 500)}
	rebuilt, ok := rsRecover(members, []*fecFrag{nil, &long, &frags[2], &frags[3]}, all)
	assert.True(t, len(rebuilt) == 0 && ok, "a fragment longer than the shards: the block is given up")
	for i := range all[0].shard {
		all[0].shard[i] ^= 0xff
	}
	rebuilt, ok = rsRecover(members, []*fecFrag{nil, &frags[1], &frags[2], &frags[3]}, all[:1])
	assert.True(t, len(rebuilt) == 0 && ok, "a length out of the shard: the block is given up")
}

func FuzzRSParse(f *testing.F) {
	f.Add(uint32(1), uint8(0), uint8(1), []byte{0, 1, 0, 2, 1, 0, 0, 0, 0, 0, 1, 7})
	f.Add(uint32(1<<32-1), uint8(3), uint8(4), []byte{2, 2, 0, 2, 1, 5, 1, 2, 0, 0, 0, 0, 0, 1, 7})
	f.Fuzz(func(t *testing.T, first uint32, j, m uint8, b []byte) {
		q, err := rsParse(first, j, m, b)
		if err != nil {
			return
		}
		if len(q.members) == 0 || len(q.members) > rsMaxData {
			t.Fatalf("%d members", len(q.members))
		}
		have := make([]*fecFrag, len(q.members))
		for i := 1; i < len(have); i++ {
			have[i] = &fecFrag{1, []byte{1}}
		}
		rsRecover(q.members, have, []*rsParity{q})
	})
}

// rsFeed hands a sender n one-fragment units of a frame of RTP time ts, the last with the marker.
func rsFeed(t *testing.T, s *rsSender, seq *uint32, ts uint32, n int, marker bool, share float64, now time.Time) (out []rsOut) {
	for i := range n {
		*seq++
		p := rtpH264(uint16(*seq), marker && i == n-1, 1, 200)
		p[4], p[5], p[6], p[7] = byte(ts>>24), byte(ts>>16), byte(ts>>8), byte(ts)
		w := (&MediaPacket{Kind: FrameVideo, Seq: *seq, Timestamp: 5, StreamID: "s1", Payload: p}).Encode()
		out = append(out, s.add("s1", *seq, [][]byte{w}, p, share, now)...)
	}
	return out
}

// blocks of an out list, as the sizes of each: data fragments and parities.
func rsShapes(t *testing.T, out []rsOut) (k, m []int) {
	for _, o := range out {
		q, err := rsParse(o.first, o.j, o.m, o.payload)
		require.NoError(t, err)
		if o.j == 0 {
			k, m = append(k, len(q.members)), append(m, int(o.m))
		}
	}
	return k, m
}

func TestRSSenderClosesABlockAtTheEndOfAFrame(t *testing.T) {
	s, now, seq := newRSSender(), time.Now(), uint32(0)
	assert.Empty(t, rsFeed(t, s, &seq, 1, 21, false, 0.10, now))
	out := rsFeed(t, s, &seq, 1, 1, true, 0.10, now)
	k, m := rsShapes(t, out)
	assert.Equal(t, []int{22}, k)
	assert.Equal(t, []int{3}, m, "10 % of 22, rounded up")
	require.Len(t, out, 3)
	assert.Equal(t, uint32(1), out[0].first)

	// a frame whose marker never came: the next frame's time closes it
	assert.Empty(t, rsFeed(t, s, &seq, 2, 5, false, 0.10, now))
	k, _ = rsShapes(t, rsFeed(t, s, &seq, 3, 1, false, 0.10, now))
	assert.Equal(t, []int{5}, k)
	// a quiet stream: age closes it
	assert.Empty(t, s.flush(0.10, now.Add(fecGroupAge)))
	k, _ = rsShapes(t, s.flush(0.10, now.Add(fecGroupAge+time.Millisecond)))
	assert.Equal(t, []int{1}, k)
	// a large frame is cut at 48 fragments
	k, m = rsShapes(t, rsFeed(t, s, &seq, 4, 100, true, 0.20, now))
	assert.Equal(t, []int{48, 48, 4}, k)
	assert.Equal(t, []int{10, 10, 1}, m)
	// no loss, no parity; any loss, at least one; never more than 16
	assert.Empty(t, rsFeed(t, s, &seq, 5, 30, true, 0, now))
	_, m = rsShapes(t, rsFeed(t, s, &seq, 6, 2, true, 0.05, now))
	assert.Equal(t, []int{1}, m)
	_, m = rsShapes(t, rsFeed(t, s, &seq, 7, 40, true, 0.9, now))
	assert.Equal(t, []int{rsMaxParity}, m)
}

// Units are never split between blocks, and the classes of a layered stream keep their own.
func TestRSSenderKeepsUnitsAndClassesApart(t *testing.T) {
	key := newKey(t)
	s, now := newRSSender(), time.Now()
	var out []rsOut
	wire, rtp := sealedUnits(t, key, pid(1), 1, 25, 1) // two fragments each
	for i := range rtp {
		rtp[i][4], rtp[i][5], rtp[i][6], rtp[i][7] = 0, 0, 0, 1
		out = append(out, s.add("s1", uint32(1+i), wire[2*i:2*i+2], rtp[i], 0.1, now)...)
	}
	k, _ := rsShapes(t, out)
	assert.Equal(t, []int{48}, k)

	// a layered stream: each frame of these ends with the marker, and its parity says its class
	s, out = newRSSender(), nil
	for i, p := range layeredFrames(t, 8) {
		w := (&MediaPacket{Kind: FrameVideo, Seq: uint32(i + 1), StreamID: "s1", Payload: p}).Encode()
		out = append(out, s.add("s1", uint32(i+1), [][]byte{w}, p, 0.1, now)...)
	}
	require.Len(t, out, 8)
	var classes []uint8
	for _, o := range out {
		classes = append(classes, o.class)
		assert.True(t, o.layered)
		assert.Equal(t, o.class, o.payload[0])
	}
	assert.Equal(t, []uint8{0, 2, 1, 2, 0, 2, 1, 2}, classes)
}

// Units of one class a few apart share a block while its runs last: an eighth run starts a new one.
func TestRSSenderStartsABlockForAnEighthRun(t *testing.T) {
	s, now := newRSSender(), time.Now()
	var out []rsOut
	for i := range 9 {
		p := rtpH264(uint16(i), false, 1, 100)
		w := (&MediaPacket{Kind: FrameVideo, Seq: uint32(1 + 3*i), StreamID: "s1", Payload: p}).Encode()
		out = append(out, s.add("s1", uint32(1+3*i), [][]byte{w}, p, 0.1, now)...)
	}
	k, _ := rsShapes(t, out)
	assert.Equal(t, []int{rsMaxRuns}, k)
}

func TestRSParityFitsADatagram(t *testing.T) {
	id := strings.Repeat("s", MaxStreamIDLen)
	frags, err := sealUnit(&MediaPacket{Kind: FrameVideo, Seq: 1, StreamID: id, Payload: make([]byte, 5000)}, newKey(t), fecReserve)
	require.NoError(t, err)
	p, err := Decode(frags[0])
	require.NoError(t, err)
	var members []fecRef
	var ff []fecFrag
	for i := range rsMaxRuns {
		members = append(members, fecRef{seq: uint32(1 + 30*i), count: 1})
		ff = append(ff, fecFrag{1, make([]byte, len(p.Payload))})
	}
	payloads, err := rsEncode(0, members, ff, 1)
	require.NoError(t, err)
	pkt := (&MediaPacket{Kind: FrameVideoRS, Seq: 1, StreamID: id, FragIdx: 0, FragCount: 1, Payload: payloads[0]}).Encode()
	assert.LessOrEqual(t, len(pkt), DatagramBudget)
}

// rsPath seals a frame of n two-fragment units, makes its parity, and returns both sides' packets.
func rsPath(t *testing.T, n int, share float64) (wire [][]byte, parities []*MediaPacket) {
	key := newKey(t)
	s, now := newRSSender(), time.Now()
	wire, rtp := sealedUnits(t, key, pid(1), 1, n, 1)
	var out []rsOut
	for i := range rtp {
		rtp[i][1] &^= 0x80
		if i == n-1 {
			rtp[i][1] |= 0x80
		}
		rtp[i][4], rtp[i][5], rtp[i][6], rtp[i][7] = 0, 0, 0, 1
		out = append(out, s.add("s1", uint32(1+i), wire[2*i:2*i+2], rtp[i], share, now)...)
	}
	for _, o := range out {
		parities = append(parities, &MediaPacket{Kind: FrameVideoRS, Seq: o.first, Broadcaster: pid(1), StreamID: o.streamID,
			FragIdx: o.j, FragCount: o.m, Payload: o.payload})
	}
	return wire, parities
}

func TestRSReceiverRebuildsTheWireFragments(t *testing.T) {
	wire, parities := rsPath(t, 10, 0.2) // 20 fragments, 4 parities
	require.Len(t, parities, 4)
	lost := map[int]bool{0: true, 1: true, 2: true, 11: true}
	for _, parityFirst := range []bool{false, true} {
		r, now := newRSReceiver(), time.Now()
		var got []fecRebuilt
		data := func() {
			for i, w := range wire {
				if !lost[i] {
					p, err := Decode(w)
					require.NoError(t, err)
					got = append(got, r.fragment(p, now)...)
				}
			}
		}
		par := func() {
			for _, q := range parities {
				out, err := r.parity(q, pid(9), now)
				require.NoError(t, err)
				got = append(got, out...)
			}
		}
		if parityFirst {
			par()
			assert.Empty(t, got)
			data()
		} else {
			data()
			par()
		}
		seen := map[string]bool{}
		for _, g := range got {
			assert.Equal(t, pid(9), g.from)
			seen[string(g.raw)] = true
		}
		require.Len(t, seen, len(lost), "parity first %v", parityFirst)
		for i := range lost {
			assert.True(t, seen[string(wire[i])], "fragment %d, parity first %v", i, parityFirst)
		}
	}
}

func TestRSReceiverWaitsForEnoughAndForgets(t *testing.T) {
	wire, parities := rsPath(t, 4, 0.2) // 8 fragments, 2 parities
	require.Len(t, parities, 2)
	r, now := newRSReceiver(), time.Now()
	feed := func(i int) []fecRebuilt {
		p, err := Decode(wire[i])
		require.NoError(t, err)
		return r.fragment(p, now)
	}
	for i := 3; i < 8; i++ {
		assert.Empty(t, feed(i))
	}
	for _, q := range parities {
		out, err := r.parity(q, pid(9), now)
		require.NoError(t, err)
		assert.Empty(t, out, "three missing, two parities")
	}
	assert.Len(t, feed(0), 2, "a third fragment came: the other two are rebuilt")
	_, err := r.parity(&MediaPacket{Kind: FrameVideoRS, Seq: 1, StreamID: "s1", FragCount: 1, Payload: []byte{1}}, pid(9), now)
	assert.Error(t, err)
	r.gc(now.Add(fecKeep + time.Millisecond))
	assert.Empty(t, r.streams)
}

// A unit that came in another number of fragments than the parity names is not the block's: nothing is made of it.
func TestRSReceiverRefusesAUnitOfAnotherShape(t *testing.T) {
	r, now := newRSReceiver(), time.Now()
	members, frags := rsBlockOf(rand.New(rand.NewSource(5)), 1, 3)
	payloads, err := rsEncode(0, members, frags, 1)
	require.NoError(t, err)
	for i, count := range []uint8{2, 1} {
		assert.Empty(t, r.fragment(&MediaPacket{Kind: FrameVideo, Seq: uint32(1 + i), Timestamp: frags[i].ts, StreamID: "s1",
			FragCount: count, Payload: frags[i].chunk}, now))
	}
	out, err := r.parity(&MediaPacket{Kind: FrameVideoRS, Seq: 1, StreamID: "s1", FragCount: 1, Payload: payloads[0]}, pid(9), now)
	require.NoError(t, err)
	assert.Empty(t, out)
}

// A second copy of a parity is not a second parity: the block keeps waiting, and the other one then repairs it.
func TestRSReceiverCountsACopyOfAParityOnce(t *testing.T) {
	wire, parities := rsPath(t, 4, 0.2) // 8 fragments, 2 parities
	require.Len(t, parities, 2)
	r, now := newRSReceiver(), time.Now()
	for i := 2; i < len(wire); i++ {
		p, err := Decode(wire[i])
		require.NoError(t, err)
		assert.Empty(t, r.fragment(p, now))
	}
	for range 2 {
		out, err := r.parity(parities[0], pid(9), now)
		require.NoError(t, err)
		assert.Empty(t, out, "two missing, one parity however often it comes")
	}
	out, err := r.parity(parities[1], pid(9), now)
	require.NoError(t, err)
	require.Len(t, out, 2)
	assert.ElementsMatch(t, wire[:2], [][]byte{out[0].raw, out[1].raw})
}

// A unit that comes after the open block's time ran out starts a new one: the old block's parity goes at once, though
// the frame is the same and no flush came.
func TestRSSenderClosesAnOldBlockWhenAUnitComes(t *testing.T) {
	s, now, seq := newRSSender(), time.Now(), uint32(0)
	assert.Empty(t, rsFeed(t, s, &seq, 1, 3, false, 0.1, now))
	assert.Empty(t, rsFeed(t, s, &seq, 1, 1, false, 0.1, now.Add(fecGroupAge)))
	k, _ := rsShapes(t, rsFeed(t, s, &seq, 1, 1, false, 0.1, now.Add(fecGroupAge+time.Millisecond)))
	assert.Equal(t, []int{4}, k)
}

// Blocks that wait for fragments are held to a number: the oldest goes for a new one.
func TestRSReceiverHoldsAsManyWaitingBlocksAsParities(t *testing.T) {
	r, now := newRSReceiver(), time.Now()
	rnd := rand.New(rand.NewSource(6))
	const blocks = fecMaxParities + 10
	var firsts [][]fecFrag
	for b := range blocks {
		members, frags := rsBlockOf(rnd, uint32(1+10*b), 2)
		payloads, err := rsEncode(0, members, frags, 1)
		require.NoError(t, err)
		out, err := r.parity(&MediaPacket{Kind: FrameVideoRS, Seq: members[0].seq, StreamID: "s1", FragCount: 1, Payload: payloads[0]}, pid(9), now)
		require.NoError(t, err)
		require.Empty(t, out)
		firsts = append(firsts, frags)
	}
	require.Len(t, r.streams, 1)
	for _, s := range r.streams {
		require.Len(t, s.blocks, fecMaxParities)
	}
	one := func(b int) []fecRebuilt {
		return r.fragment(&MediaPacket{Kind: FrameVideo, Seq: uint32(1 + 10*b), Timestamp: firsts[b][0].ts, StreamID: "s1",
			FragCount: 1, Payload: firsts[b][0].chunk}, now)
	}
	assert.Empty(t, one(0), "the oldest block was let go")
	assert.Len(t, one(blocks-1), 1, "the newest waits")
}
