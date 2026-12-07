package node

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/carrier/noise3"
)

// A punch network with no socket cannot punch: a node that has only that takes itself for one that
// does not punch, so it asks no relay for addresses and gives none away for nothing.
func TestPunchNetworkWithoutASocketIsNoPunching(t *testing.T) {
	t.Parallel()
	p := &Noise3Punch{}
	r := &Runtime{cfg: Config{PunchNet: p, Profile: Profile{UDP: UDPFull}}}
	if r.punchEnabled() {
		t.Fatal("punching is on with no socket to punch from")
	}
	p.attach(&noise3.Listener{})
	if !r.punchEnabled() {
		t.Fatal("punching is off although the listener is up")
	}
}
