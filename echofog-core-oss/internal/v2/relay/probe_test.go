package relay

import (
	"context"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

func probeWorld(t *testing.T, reached *atomic.Int32, open uint16) (*world, *side) {
	t.Helper()
	signer := newTNode(t)
	w := newWorld(t, ServerConfig{Self: [32]byte{7},
		Reach: func(_ context.Context, _ Peer, a netip.AddrPort, _ [16]byte) bool {
			reached.Add(1)
			return a.Port() == open
		},
		Sign: signer.device.Sign,
	})
	w.probeKey = signer.device.Public()
	return w, w.join(newTNode(t), "198.51.100.7", false)
}

func probe(w *world, s *side, addr string) (ReachResult, error) {
	ctx, cancel := context.WithTimeout(w.ctx, 3*time.Second)
	defer cancel()
	return Probe(ctx, s.open, ReachProbe{Addr: netip.MustParseAddrPort(addr), Nonce: [16]byte{1, 2, 3}})
}

// A relay dials the asker back at its own public address and signs what came of it.
func TestAReachProbeIsAnsweredWithASignedResult(t *testing.T) {
	var reached atomic.Int32
	w, a := probeWorld(t, &reached, 4433)
	res, err := probe(w, a, "198.51.100.7:4433")
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.Node != [32]byte{7} || res.Nonce != [16]byte{1, 2, 3} || res.Addr.String() != "198.51.100.7:4433" || res.Time == 0 {
		t.Fatalf("%+v", res)
	}
	if err := res.Verify(w.probeKey); err != nil {
		t.Fatal(err)
	}
	if res.Verify(newTNode(t).device.Public()) == nil {
		t.Fatal("verified with another key")
	}
	changed := res
	changed.OK = false
	if changed.Verify(w.probeKey) == nil {
		t.Fatal("a changed result verified")
	}
}

func TestAClosedPortIsSaidToBeClosed(t *testing.T) {
	var reached atomic.Int32
	w, a := probeWorld(t, &reached, 4433)
	res, err := probe(w, a, "198.51.100.7:4434")
	if err != nil || res.OK || res.Verify(w.probeKey) != nil {
		t.Fatalf("%+v %v", res, err)
	}
}

// A relay dials nothing but the public address it sees the asker at, and one asker once in ten
// minutes: otherwise anyone could point it at others or into its own network.
func TestAReachProbeCannotBeAimedElsewhere(t *testing.T) {
	var reached atomic.Int32
	w, a := probeWorld(t, &reached, 4433)
	for _, addr := range []string{"127.0.0.1:4433", "10.0.0.1:4433", "192.168.1.1:4433", "100.64.1.1:4433",
		"169.254.1.1:4433", "[fd00::1]:4433", "198.51.100.8:4433", "198.51.100.7:0"} {
		other := w.join(newTNode(t), "198.51.100.7", false)
		if res, err := probe(w, other, addr); err == nil {
			t.Errorf("%s: %+v", addr, res)
		}
	}
	local := w.join(newTNode(t), "10.1.2.3", false)
	if res, err := probe(w, local, "10.1.2.3:4433"); err == nil {
		t.Errorf("an asker on a private address: %+v", res)
	}
	if n := reached.Load(); n != 0 {
		t.Fatalf("the relay dialled %d times", n)
	}
	if _, err := probe(w, a, "198.51.100.7:4433"); err != nil {
		t.Fatal(err)
	}
	if _, err := probe(w, a, "198.51.100.7:4433"); err == nil {
		t.Fatal("a second probe at once")
	}
	if n := reached.Load(); n != 1 {
		t.Fatalf("the relay dialled %d times", n)
	}
}
