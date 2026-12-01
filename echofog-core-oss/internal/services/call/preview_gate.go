package call

import (
	"encoding/binary"
	"time"

	"github.com/echofog/echofog-core/pkg/videolayer"
)

// PreviewMaxFPS is the most frames a second the broadcaster's own preview takes from the bridge. The
// preview is for the person's own eyes: it must not carry a 120 fps capture through the loopback and the
// webview's decoder (STREAM-FREEZE-3). The viewers are not touched: they get the stream as before.
const PreviewMaxFPS = 30

// previewGate decides which packets of our own screen go to the preview: only the base temporal layer
// (a stream whose encoder makes layers: a quarter of the frame rate at three layers), and at most
// PreviewMaxFPS frames a second. A stream that marks no layers goes through the same frame rate gate.
// It is written by one goroutine only (the capture's publish).
type previewGate struct {
	frame   uint32    // the frame the last decision was for
	seen    bool      // a decision has been made
	allowed bool      // that frame went to the preview
	last    time.Time // when the last frame went to the preview
	next    uint16    // the sequence number the preview's next packet carries (renumbered in a row)
}

// previewMinGap is the least time between two frames the preview takes.
const previewMinGap = time.Second / PreviewMaxFPS

// forward decides whether the RTP packet (plain) goes to the preview at now, and returns the copy the
// preview gets: its sequence number renumbered in a row, so the decoder sees no hole (FREEZE-3c G1). The
// viewers keep the original packet. A stream that marks no layers is not thinned at all.
func (g *previewGate) forward(plain []byte, now time.Time) ([]byte, bool) {
	if !g.decide(plain, now) {
		return nil, false
	}
	out := append([]byte(nil), plain...)
	binary.BigEndian.PutUint16(out[2:4], g.next)
	g.next++
	return out, true
}

// allow reports whether the packet goes to the preview (the decision of forward, without the copy).
func (g *previewGate) allow(plain []byte, now time.Time) bool {
	return g.decide(plain, now)
}

// decide is the frame decision: all packets of a frame get the same answer, so the preview never shows a
// frame with holes; a stream without layers is never held back.
func (g *previewGate) decide(plain []byte, now time.Time) bool {
	if len(plain) < 12 {
		return false
	}
	m, _, marked := videolayer.Find(plain)
	if !marked {
		return true
	}
	// the frame's first packet's sequence number, in 16 bits so that a frame across the wrap keeps its name
	key := uint32(binary.BigEndian.Uint16(plain[2:4]) - m.Index)
	if g.seen && key == g.frame {
		return g.allowed
	}
	// FREEZE-1c item 3: the base layer goes whole; the frame-rate limit is for the upper layers only
	ok := true
	upper := m.Class() != 0
	if upper && !g.last.IsZero() && now.Sub(g.last) < previewMinGap {
		ok = false
	}
	g.frame, g.seen, g.allowed = key, true, ok
	if ok && upper {
		g.last = now
	}
	return ok
}
