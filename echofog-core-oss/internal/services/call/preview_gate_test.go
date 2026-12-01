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

// base-layer frames only, at most 30 a second: the preview of a 120 fps stream with three layers
func TestPreviewTakesOnlyTheBaseLayer(t *testing.T) {
	var g previewGate
	start := time.Unix(100, 0)
	took := 0
	seq := uint16(0)
	// 120 frames a second, every frame one packet; layer = frame index % 4 (0 is the base)
	for i := 0; i < 120; i++ {
		now := start.Add(time.Duration(i) * time.Second / 120)
		tid := uint8(i % 4 % 3) // layers 0, 1, 2 (the 4th frame is base again)
		m := videolayer.Mark{TID: tid, Start: true, End: true, Count: 1}
		p := packet(t, seq, uint32(i*750), &m)
		seq++
		if g.allow(p, now) {
			took++
			if tid != 0 {
				t.Fatalf("frame %d (layer %d) went to the preview", i, tid)
			}
		}
	}
	if took == 0 || took > 30 {
		t.Fatalf("preview took %d frames of 120 in a second, want 1..30", took)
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
	if got := frame(3, 1, 3); got != 0 {
		t.Fatalf("layer-1 frame: %d packets went, want none", got)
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
	if took == 0 || took > 30 {
		t.Fatalf("unmarked stream: preview took %d of 120, want 1..30", took)
	}
	_ = binary.BigEndian
}
