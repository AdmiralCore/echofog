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
}

// previewMinGap is the least time between two frames the preview takes.
const previewMinGap = time.Second / PreviewMaxFPS

// allow reports whether the RTP packet (plain) goes to the preview at now. All packets of a frame get
// the same answer, so the preview never shows a frame with holes.
func (g *previewGate) allow(plain []byte, now time.Time) bool {
	if len(plain) < 12 {
		return false
	}
	seq := uint32(binary.BigEndian.Uint16(plain[2:4]))
	m, _, marked := videolayer.Find(plain)
	var key uint32
	if marked {
		key = seq - uint32(m.Index) // the frame's first packet's sequence number
	} else {
		key = binary.BigEndian.Uint32(plain[4:8]) // the RTP timestamp names the frame
	}
	if g.seen && key == g.frame {
		return g.allowed
	}
	ok := true
	if marked && m.Class() != 0 {
		ok = false // a layer above the base
	}
	if ok && !g.last.IsZero() && now.Sub(g.last) < previewMinGap {
		ok = false
	}
	g.frame, g.seen, g.allowed = key, true, ok
	if ok {
		g.last = now
	}
	return ok
}
