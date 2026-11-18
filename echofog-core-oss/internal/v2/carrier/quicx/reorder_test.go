package quicx

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mux"
)

// STREAM-FIX-3 (F3): a line with jitter and no loss at all makes packets overtake each other by more than
// the 3 packets / 9/8 RTT the loss detector tolerates. Every overtaken packet is declared lost, the window
// collapses to two packets and 12 Mbit/s of datagrams are held at ~1.5 (STREAM-INV-3). Without the media
// floor (datagrams the session does not count as its own call media, as on a relay leg) only the
// connection's own controller rules them, so the loss detector's tolerance is what is measured here.
func TestJitterWithoutLossDoesNotCollapseTheWindow(t *testing.T) {
	if testing.Short() {
		t.Skip("emulated line, several seconds per case")
	}
	const offered = 12.0
	for _, kind := range []string{"noise3", "reality2"} {
		for _, j := range []time.Duration{2 * time.Millisecond, 5 * time.Millisecond} {
			t.Run(kind+"/"+j.String(), func(t *testing.T) {
				up, down := newLink(20, 15*time.Millisecond, 0, 7), newLink(20, 15*time.Millisecond, 0, 8)
				up.jitter, down.jitter = j, j
				e := newLineEnv(t, kind, up, down)
				cConn, sConn := e.connect()
				c, s := e.wrap(cConn, true), e.wrap(sConn, false)
				bits := offerWith(t, c, s, offered, min(c.MaxDatagramSize(), 880), 3*time.Second, 9*time.Second, false)
				t.Logf("%s jitter %v: %.2f of %.1f Mbit/s, lost inside the sender %+v", kind, j, bits/1e6, offered, mux.LossOf(c))
				if bits < 0.95*offered*1e6 {
					t.Fatalf("delivered %.2f Mbit/s of %.1f offered (need 95 %%): the window collapsed on jitter", bits/1e6, offered)
				}
			})
		}
	}
}
