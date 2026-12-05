package nativecap

import (
	"slices"
	"testing"
	"time"

	"github.com/echofog/echofog-core/pkg/videolayer"
	"github.com/pion/rtp"
)

const refStep60 = time.Second / 60

func ptsAt(i int) time.Duration { return time.Duration(i) * refStep60 }

// rtpFrom maps frame times to RTP timestamps that wrap between frames 3 and 4.
func rtpFrom(pts time.Duration) uint32 { return ^uint32(0) - 5000 + rtpTicks(pts) }

// refGiven is a state that was given frames 0..n-1, the first a keyframe.
func refGiven(n int) *refState {
	r := &refState{}
	for i := range n {
		r.given(ptsAt(i), i == 0)
	}
	return r
}

func TestRefBufferAndWindow(t *testing.T) {
	for _, c := range []struct{ w, h, dpb int }{{1280, 720, 8}, {1920, 1080, 8}, {2560, 1440, 8}, {3840, 2160, 5}} {
		if got := dpbFrames(c.w, c.h); got != c.dpb {
			t.Errorf("%dx%d: DPB %d, want %d", c.w, c.h, got, c.dpb)
		}
	}
	if refWindow(8) != 14 || refWindow(5) != 8 {
		t.Errorf("windows %d and %d, want 14 and 8", refWindow(8), refWindow(5))
	}
}

// The frames newer than the one asked for are dropped, up to the window; beyond it nothing is.
func TestRefPlanDropsWhatIsNewerWithinTheWindow(t *testing.T) {
	r := refGiven(40)
	drop, base, ok := r.plan(rtpFrom(ptsAt(25)), rtpFrom, 14)
	if !ok || base != ptsAt(25) || len(drop) != 14 || drop[0] != ptsAt(26) || drop[13] != ptsAt(39) {
		t.Fatalf("14 frames behind: ok %v base %v drop %v", ok, base, drop)
	}
	if _, _, ok := r.plan(rtpFrom(ptsAt(24)), rtpFrom, 14); ok {
		t.Fatal("15 frames behind was taken")
	}
	// the newest frame itself: nothing to drop, and a recovery frame all the same
	drop, base, ok = r.plan(rtpFrom(ptsAt(39)), rtpFrom, 14)
	if !ok || base != ptsAt(39) || len(drop) != 0 {
		t.Fatalf("the newest: ok %v base %v drop %v", ok, base, drop)
	}
	// a time between two frames names the older one
	if _, base, ok = r.plan(rtpFrom(ptsAt(30))+7, rtpFrom, 14); !ok || base != ptsAt(30) {
		t.Fatalf("between frames: ok %v base %v", ok, base)
	}
}

// A keyframe newer than what is asked for leaves nothing to code from; neither does a time older
// than every frame kept.
func TestRefPlanRefusesWhatItCannotCodeFrom(t *testing.T) {
	r := refGiven(10)
	r.given(ptsAt(10), true)
	r.given(ptsAt(11), false)
	if _, _, ok := r.plan(rtpFrom(ptsAt(8)), rtpFrom, 14); ok {
		t.Fatal("coded from before a keyframe")
	}
	if _, _, ok := r.plan(rtpFrom(ptsAt(10)), rtpFrom, 14); !ok {
		t.Fatal("the keyframe itself is a base")
	}
	if _, _, ok := refGiven(10).plan(rtpFrom(0)-9000, rtpFrom, 14); ok {
		t.Fatal("older than the stream")
	}
	if _, _, ok := (&refState{}).plan(0, rtpFrom, 14); ok {
		t.Fatal("nothing encoded yet")
	}
	// a keyframe the encoder made by itself counts too, once it came out
	r = refGiven(12)
	r.came(ptsAt(9), true, true, 0, recMark{})
	if _, _, ok := r.plan(rtpFrom(ptsAt(7)), rtpFrom, 14); ok {
		t.Fatal("coded from before the encoder's own keyframe")
	}
}

// Dropped frames are no base for a later ask, and the next frame carries the older base.
func TestRefDroppedFramesAreNoBase(t *testing.T) {
	r := refGiven(20)
	drop, base, ok := r.plan(rtpFrom(ptsAt(15)), rtpFrom, 14)
	if !ok {
		t.Fatal("refused")
	}
	r.dropped(drop, base)
	// before any frame went: one that has frame 17 still lacks it as a base, and is answered from 15
	drop, base, ok = r.plan(rtpFrom(ptsAt(17)), rtpFrom, 14)
	if !ok || base != ptsAt(15) || len(drop) != 0 {
		t.Fatalf("ok %v base %v drop %v", ok, base, drop)
	}
	r.dropped(drop, base)
	if m := r.given(ptsAt(20), false); !m.set || m.base != ptsAt(15) {
		t.Fatalf("the next frame carries %+v", m)
	}
	if m := r.given(ptsAt(21), false); m.set {
		t.Fatalf("and the one after nothing: %+v", m)
	}
	// the window counts the dropped frames too: they still fill the buffer
	if _, _, ok := r.plan(rtpFrom(ptsAt(17)), rtpFrom, 5); ok {
		t.Fatal("6 frames past the base with a window of 5")
	}
	// two asks before a frame goes: the older base stands
	r = refGiven(20)
	for _, at := range []int{12, 18} {
		drop, base, ok = r.plan(rtpFrom(ptsAt(at)), rtpFrom, 14)
		if !ok {
			t.Fatal("refused")
		}
		r.dropped(drop, base)
	}
	if m := r.given(ptsAt(20), false); m.base != ptsAt(12) {
		t.Fatalf("base %v, want frame 12", m.base)
	}
	// a forced keyframe needs no mark
	drop, base, _ = r.plan(rtpFrom(ptsAt(20)), rtpFrom, 14)
	r.dropped(drop, base)
	if m := r.given(ptsAt(21), true); m.set {
		t.Fatalf("a keyframe marked: %+v", m)
	}
}

// The first frame out after a drop carries the mark, and when it is of an upper layer, which a
// relay may leave out, so does the next frame of the base. A keyframe carries none.
func TestRefMarkReachesTheBaseLayer(t *testing.T) {
	m := recMark{set: true, base: ptsAt(3)}
	r := refGiven(12)
	if got := r.came(ptsAt(4), false, true, 2, m); got != m {
		t.Fatalf("the first frame out: %+v", got)
	}
	if got := r.came(ptsAt(5), false, true, 1, recMark{}); got.set {
		t.Fatalf("a middle frame after it: %+v", got)
	}
	if got := r.came(ptsAt(6), false, true, 0, recMark{}); got != m {
		t.Fatalf("the next base frame: %+v", got)
	}
	if got := r.came(ptsAt(10), false, true, 0, recMark{}); got.set {
		t.Fatalf("the base after that: %+v", got)
	}
	// the first one out is already of the base
	r.came(ptsAt(8), false, true, 0, m)
	if got := r.came(ptsAt(9), false, true, 0, recMark{}); got.set {
		t.Fatalf("%+v", got)
	}
	// the encoder made a keyframe of it
	if got := r.came(ptsAt(11), true, true, 0, m); got.set {
		t.Fatalf("a keyframe marked: %+v", got)
	}
	r.came(ptsAt(4), false, true, 2, m)
	r.came(ptsAt(5), true, true, 0, recMark{})
	if got := r.came(ptsAt(6), false, true, 0, recMark{}); got.set {
		t.Fatalf("carried past a keyframe: %+v", got)
	}
}

// Every packet of a recovery frame carries the base's timestamp, within the MTU.
func TestPacketizerMarksARecoveryFrame(t *testing.T) {
	au := annexB(append([]byte{0x41}, slices.Repeat([]byte{0xab}, 5000)...))
	p := newPacketizer(1100)
	pkts := p.packetsFor(au, frameLayer{rec: true, base: 4000})
	if len(pkts) < 5 {
		t.Fatalf("%d packets", len(pkts))
	}
	for i, b := range pkts {
		if len(b) > 1100 {
			t.Fatalf("packet %d is %d bytes", i, len(b))
		}
		if base, ok := videolayer.FindRecovery(b); !ok || base != 4000 {
			t.Fatalf("packet %d: recovery %v %d", i, ok, base)
		}
		if _, _, ok := videolayer.Find(b); !ok {
			t.Fatalf("packet %d lost its layer mark", i)
		}
		var pk rtp.Packet
		if err := pk.Unmarshal(b); err != nil {
			t.Fatal(err)
		}
	}
	for i, b := range p.packetsFor(au, frameLayer{}) {
		if _, ok := videolayer.FindRecovery(b); ok {
			t.Fatalf("packet %d of an ordinary frame is marked", i)
		}
	}
}

// packetsFor packs a layered frame.
func (p *packetizer) packetsFor(au []byte, l frameLayer) (out [][]byte) {
	p.frame(true, au, 9000, l, false, func(b [][]byte) { out = b })
	return out
}
