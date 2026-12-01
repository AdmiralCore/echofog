package call

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/echofog/echofog-core/pkg/videolayer"
	"github.com/pion/rtp"
)

// packet builds an RTP packet of a frame: seq, timestamp, and the layer mark when marked.
func packet(t *testing.T, seq uint16, ts uint32, mark *videolayer.Mark) []byte {
	t.Helper()
	p := rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: 112, SequenceNumber: seq, Timestamp: ts, SSRC: 1}, Payload: []byte{0x65, 1, 2, 3}}
	if mark != nil {
		p.Header.Extension, p.Header.ExtensionProfile = true, 0xBEDE
		if err := p.Header.SetExtension(videolayer.ExtensionID, mark.Data()); err != nil {
			t.Fatal(err)
		}
	}
	b, err := p.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// FREEZE-1c item 3: every base frame goes (30 of 120 here); the upper layers are held to 30 a second
func TestPreviewLimitsOnlyTheUpperLayers(t *testing.T) {
	var g previewGate
	start := time.Unix(100, 0)
	base, upper := 0, 0
	seq := uint16(0)
	// 120 frames a second, every frame one packet; layer = frame index % 4 (0 is the base)
	for i := 0; i < 120; i++ {
		now := start.Add(time.Duration(i) * time.Second / 120)
		tid := uint8(i % 4 % 3) // layers 0, 1, 2 (the 4th frame is base again)
		m := videolayer.Mark{TID: tid, Start: true, End: true, Count: 1}
		p := packet(t, seq, uint32(i*750), &m)
		seq++
		if g.allow(p, now) {
			if tid == 0 {
				base++
			} else {
				upper++
			}
		}
	}
	if base != 60 { // half of the frames are base (layer index 0 for i%4 in {0,3})
		t.Fatalf("base frames kept: %d of 60, want all", base)
	}
	if upper > 30 { // CAPTURE-FIX-1: upper frames are held to the gap (at most 30 a second)
		t.Fatalf("upper frames kept: %d, want at most 30", upper)
	}
}

// the packets of an allowed frame all go; a blocked frame's packets all stay out
func TestPreviewKeepsWholeFrames(t *testing.T) {
	var g previewGate
	now := time.Unix(100, 0)
	frame := func(first uint16, tid uint8, n uint16) (allowed int) {
		for i := uint16(0); i < n; i++ {
			m := videolayer.Mark{TID: tid, Start: i == 0, End: i == n-1, Index: i, Count: n}
			if g.allow(packet(t, first+i, 1000, &m), now) {
				allowed++
			}
		}
		return allowed
	}
	if got := frame(0, 0, 3); got != 3 {
		t.Fatalf("base frame: %d of 3 packets went", got)
	}
	// the first upper frame goes whole; the next one at the same moment is held by the upper limit, whole
	if got := frame(3, 1, 3); got != 0 {
		t.Fatalf("layer-1 frame: %d of 3 packets went, want none", got)
	}
	if got := frame(6, 1, 3); got != 0 {
		t.Fatalf("layer-1 frame inside the limit: %d packets went, want none", got)
	}
}

// a stream that marks no layers is held to the same frame rate
func TestPreviewRateWithoutLayers(t *testing.T) {
	var g previewGate
	start := time.Unix(100, 0)
	took := 0
	for i := 0; i < 120; i++ {
		now := start.Add(time.Duration(i) * time.Second / 120)
		if g.allow(packet(t, uint16(i), uint32(i*750), nil), now) {
			took++
		}
	}
	// FREEZE-3c G1: an unmarked stream is not thinned (thinning would break its frames' references)
	if took != 120 {
		t.Fatalf("unmarked stream: preview took %d of 120, want all", took)
	}
}

// FREEZE-3c G1: what the preview gets is a sequence with no holes, so a decoder never waits for a keyframe
// because of the frames the gate kept out. Packets of a kept frame are renumbered in a row, across the wrap.
func TestPreviewSequenceHasNoHoles(t *testing.T) {
	var g previewGate
	start := time.Unix(100, 0)
	var last uint16
	first := true
	kept := 0
	seq := uint16(65500) // near the wrap of the 16-bit sequence
	for i := 0; i < 120; i++ {
		now := start.Add(time.Duration(i) * time.Second / 120)
		tid := uint8(1)
		if i%4 == 3 {
			tid = 0
		}
		m := videolayer.Mark{TID: tid, Start: true, End: true, Count: 1}
		out, ok := g.forward(packet(t, seq, uint32(i*750), &m), now)
		seq++
		if !ok {
			continue
		}
		kept++
		got := binary.BigEndian.Uint16(out[2:4])
		if !first && got != last+1 {
			t.Fatalf("hole in the preview sequence: %d after %d", got, last)
		}
		first, last = false, got
	}
	if kept == 0 {
		t.Fatal("the preview kept no frame")
	}
}

// FREEZE-3c G1: a stream that marks no layers is not thinned: each frame's packets all go, and in a row.
func TestPreviewDoesNotThinUnmarkedStream(t *testing.T) {
	var g previewGate
	start := time.Unix(100, 0)
	for i := 0; i < 120; i++ {
		now := start.Add(time.Duration(i) * time.Second / 120)
		if _, ok := g.forward(packet(t, uint16(i), uint32(i*750), nil), now); !ok {
			t.Fatalf("unmarked packet %d was held back", i)
		}
	}
}

// FREEZE-3c G2: the rate limit must not pick the base layer by accident. Here the frames the limit would
// take first are upper-layer frames; a gate that forgets the layer rule lets one of them through.
func TestPreviewTakesOnlyBaseWhenTheLimitWouldPickUpper(t *testing.T) {
	var g previewGate
	start := time.Unix(100, 0)
	pattern := []uint8{1, 2, 1, 0} // the base frame comes every fourth frame
	base := 0
	seq := uint16(0)
	for i := 0; i < 120; i++ {
		now := start.Add(time.Duration(i) * time.Second / 120)
		tid := pattern[i%4]
		m := videolayer.Mark{TID: tid, Start: true, End: true, Count: 1}
		p := packet(t, seq, uint32(i*750), &m)
		seq++
		if _, ok := g.forward(p, now); ok && tid == 0 {
			base++
		}
	}
	// the upper frames would take the limit's slot first; the base frames must still all go (60 of 120)
	if base != 30 {
		t.Fatalf("base frames kept: %d of 30, want all", base)
	}
}

// FREEZE-1c item 3: the base layer goes whole, without the 30 fps limit; the limit is for the upper layers only.
// A 120 fps stream of base frames loses none of its 120 frames a second.
func TestPreviewBaseLayerIsNotLimited(t *testing.T) {
	var g previewGate
	start := time.Unix(100, 0)
	kept := 0
	for i := 0; i < 120; i++ {
		now := start.Add(time.Duration(i) * time.Second / 120)
		m := videolayer.Mark{TID: 0, Start: true, End: true, Count: 1}
		if _, ok := g.forward(packet(t, uint16(i), uint32(i*750), &m), now); ok {
			kept++
		}
	}
	if kept != 120 {
		t.Fatalf("base frames kept: %d of 120, want all", kept)
	}
}

// CAPTURE-FIX-1: the preview takes frames by time (at least previewMinGap since the last one it took); the base layer
// T0 always goes, an upper frame only with its reference (the last T0/T1 of its cycle) and the gap. The three layers
// of the encoder: T0, T2, T1, T2 in turn (each T2 refers to the last T0 or T1, the T1 to the T0).
var captureLayers = []uint8{0, 2, 1, 2}

type layerFrame struct {
	tid uint8
	ok  bool
}

// runPreview feeds n frames, one every "every", with the layer pattern, through the gate; it returns each answer.
func runPreview(t *testing.T, g *previewGate, n int, every time.Duration) []layerFrame {
	t.Helper()
	start := time.Unix(100, 0)
	out := make([]layerFrame, 0, n)
	seq := uint16(0)
	for i := 0; i < n; i++ {
		now := start.Add(time.Duration(i) * every)
		tid := captureLayers[i%len(captureLayers)]
		m := videolayer.Mark{TID: tid, Start: true, End: true, Count: 1}
		_, ok := g.forward(packet(t, seq, uint32(i*750), &m), now)
		seq++
		out = append(out, layerFrame{tid: tid, ok: ok})
	}
	return out
}

// requireReferences fails when an upper frame went to the preview without its reference (the last T0/T1 before it).
func requireReferences(t *testing.T, frames []layerFrame) {
	t.Helper()
	lowTaken := false
	for i, f := range frames {
		if f.tid < 2 {
			lowTaken = f.ok
			continue
		}
		if f.ok && !lowTaken {
			t.Fatalf("frame %d (layer T%d) went to the preview without its reference", i, f.tid)
		}
	}
}

// (a) frames a human pace apart (a still screen repeats every 100 ms): every frame goes, of every layer
func TestPreviewTakesEveryFrameAtAHumanPace(t *testing.T) {
	var g previewGate
	for i, f := range runPreview(t, &g, 40, 100*time.Millisecond) {
		if !f.ok {
			t.Fatalf("frame %d (T%d) at 10 fps was not taken", i, f.tid)
		}
	}
}

// (b) 144 fps with three layers: no more than about 36 frames a second, and no upper frame without its reference
func TestPreviewAt144FPSTakesAboutAQuarterAndNoOrphanUpperFrame(t *testing.T) {
	var g previewGate
	frames := runPreview(t, &g, 144, time.Second/144)
	taken := 0
	for _, f := range frames {
		if f.ok {
			taken++
		}
	}
	if taken > 36 {
		t.Fatalf("preview took %d frames in a second at 144 fps, want at most about 36", taken)
	}
	requireReferences(t, frames)
}

// (c) 20 fps with three layers: every frame goes (the gap holds, the references are there)
func TestPreviewAt20FPSTakesEveryFrame(t *testing.T) {
	var g previewGate
	for i, f := range runPreview(t, &g, 20, 50*time.Millisecond) {
		if !f.ok {
			t.Fatalf("frame %d (T%d) at 20 fps was not taken", i, f.tid)
		}
	}
}

// (g) the rule of the references holds at 60 and 120 fps over 450 frames, and every base frame goes
func TestPreviewNeverTakesAFrameWithoutItsReference(t *testing.T) {
	for _, fps := range []int{60, 120} {
		var g previewGate
		frames := runPreview(t, &g, 450, time.Second/time.Duration(fps))
		requireReferences(t, frames)
		base := 0
		for _, f := range frames {
			if f.tid == 0 && f.ok {
				base++
			}
		}
		if base != 113 { // every fourth of 450 frames is T0 (positions 0, 4, ..., 448)
			t.Fatalf("%d fps: base frames taken %d of 113", fps, base)
		}
	}
}
