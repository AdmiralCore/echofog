package main

import (
	"math"
	"testing"
)

// script loses the packets at the given places of the wire.
type script struct {
	n    int
	lost map[int]bool
}

func (s *script) Lost() bool { s.n++; return s.lost[s.n-1] }

func lose(i ...int) *script {
	m := map[int]bool{}
	for _, v := range i {
		m[v] = true
	}
	return &script{lost: m}
}

// one delta frame of 40 packets: four lanes of ten, so four parities follow it
func oneFrame() []frame { return []frame{{Bytes: 40 * packetBytes}} }

func TestXORRepairsOneLossOfAGroupAndNotTwo(t *testing.T) {
	r := simXOR(oneFrame(), 60, lose(0, 1, 2, 3)) // one in each lane
	if r.Data != 40 || r.Parity != 4 || r.Missed != 0 || r.Broken != 0 {
		t.Fatalf("a burst of four: %+v", r)
	}
	r = simXOR(oneFrame(), 60, lose(0, 4)) // both of lane 0
	if r.Missed != 2 || r.Broken != 1 {
		t.Fatalf("two of a group: %+v", r)
	}
	r = simXOR(oneFrame(), 60, lose(0, 37)) // the packet and its lane's parity, sent right after the packet that filled it
	if r.Missed != 1 || r.Broken != 1 {
		t.Fatalf("parity lost: %+v", r)
	}
}

func TestXORKeyframeGroupsAreFour(t *testing.T) {
	r := simXOR([]frame{{Bytes: 40 * packetBytes, Key: true}}, 60, lose())
	if r.Parity != 12 { // each lane: 4, 4 and the 2 left open
		t.Fatalf("parities %d, want 12", r.Parity)
	}
}

func TestRSRepairsAsManyAsItsParity(t *testing.T) {
	f := []frame{{Bytes: 20 * packetBytes}}
	r := simRS(f, 0.2, lose(0, 5, 9, 21)) // 4 parities: three data and one parity lost
	if r.Parity != 4 || r.Broken != 0 || r.Missed != 0 {
		t.Fatalf("%+v", r)
	}
	r = simRS(f, 0.2, lose(0, 1, 2, 3, 4))
	if r.Broken != 1 || r.Missed != 5 {
		t.Fatalf("one too many: %+v", r)
	}
	if r = simRS(f, 0, lose(0)); r.Parity != 0 || r.Broken != 1 {
		t.Fatalf("no parity: %+v", r)
	}
	// a block holds at most 255 packets of the field: a big frame is split
	if r = simRS([]frame{{Bytes: 600 * packetBytes}}, 0.2, lose()); r.Parity != 120 {
		t.Fatalf("split frame parities %d", r.Parity)
	}
}

func TestGilbertHasTheAskedLossAndBurst(t *testing.T) {
	for _, burst := range []float64{1, 3, 8} {
		ch := gilbertAvg(0.02, burst, 1)
		lost, bursts, in := 0, 0, false
		const n = 2_000_000
		for i := 0; i < n; i++ {
			l := ch.Lost()
			if l {
				lost++
				if !in {
					bursts++
				}
			}
			in = l
		}
		if p := float64(lost) / n; math.Abs(p-0.02) > 0.002 {
			t.Errorf("burst %v: loss %v", burst, p)
		}
		want := burst
		if burst == 1 {
			want = 1 // a lost packet is followed by a good one
		}
		if got := float64(lost) / float64(bursts); math.Abs(got-want) > 0.1*want {
			t.Errorf("burst %v: mean %v", burst, got)
		}
	}
}

func TestFieldInverts(t *testing.T) {
	for a := 1; a < 256; a++ {
		if gfMul(byte(a), gfInv(byte(a))) != 1 {
			t.Fatalf("a=%d", a)
		}
	}
}

func BenchmarkXORPacket(b *testing.B) {
	dst, src := make([]byte, 1200), make([]byte, 1200)
	b.SetBytes(1200)
	for i := 0; i < b.N; i++ {
		xorInto(dst, src)
	}
}

func BenchmarkRSMulAddPacket(b *testing.B) {
	dst, src := make([]byte, 1200), make([]byte, 1200)
	for i := range src {
		src[i] = byte(i * 7)
	}
	b.SetBytes(1200)
	for i := 0; i < b.N; i++ {
		mulAdd(dst, src, byte(i%254)+2)
	}
}

// A block over two frames pools their parity: two losses in the first are repaired, which a block of its own is not.
// The limit closes a block before its span does.
func TestSpanPoolsTheParityOfFrames(t *testing.T) {
	two := []frame{{Bytes: 10 * packetBytes}, {Bytes: 10 * packetBytes}}
	if r := simSpan(two, 0.1, 1, 48, lose(1, 2)); r.Broken != 1 || r.Parity != 2 || r.Missed != 2 {
		t.Fatalf("a frame a block: %+v", r)
	}
	if r := simSpan(two, 0.1, 2, 48, lose(1, 2)); r.Broken != 0 || r.Parity != 2 || r.Frames != 2 {
		t.Fatalf("two frames a block: %+v", r)
	}
	// limit 15: 15 and 5 data packets, parities 2 and 1; three losses in the first block take both its frames
	if r := simSpan(two, 0.1, 4, 15, lose(1, 2, 11)); r.Parity != 3 || r.Broken != 2 || r.Missed != 3 {
		t.Fatalf("closed at the limit: %+v", r)
	}
}
