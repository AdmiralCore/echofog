package node_test

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/node"
)

func withDatagrams(c *node.Config) { c.Features = node.AppFeatures() }

// Two clients that both offer relay-datagram move the media of a relayed call onto a datagram circuit:
// the relay forwards it as RELAY_DGRAM, and the call hears it all the same.
func TestRelayedMediaTravelsOnADatagramCircuit(t *testing.T) {
	t.Parallel()
	w := newRelayedCall(t, nil, withDatagrams, withDatagrams)
	stop := make(chan struct{})
	defer close(stop)
	go w.talk(stop)
	waitFor(t, 15*time.Second, "media through a datagram circuit", func() bool {
		return w.relay.rt.RelayStats().Forwarded.Load() > 50 && w.count() > 50
	})
}

// With one end that does not offer the feature, nothing changes: no datagram circuit, media on the
// stream circuit, no refusal.
func TestRelayedMediaStaysOnTheStreamWithoutTheFeatureAtOneEnd(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ caller, callee func(*node.Config) }{
		"the callee does not offer it": {withDatagrams, nil},
		"the caller does not offer it": {nil, withDatagrams},
	} {
		t.Run(name, func(t *testing.T) {
			w := newRelayedCall(t, nil, c.caller, c.callee)
			stop := make(chan struct{})
			defer close(stop)
			go w.talk(stop)
			waitFor(t, 15*time.Second, "media", func() bool { return w.count() > 100 })
			if n := w.relay.rt.RelayStats().Forwarded.Load(); n != 0 {
				t.Fatalf("the relay forwarded %d datagrams of a circuit nobody should have opened", n)
			}
		})
	}
}

// A DGRAM_ATTACH that names no circuit the node was offered, a path it has not, or a circuit again after it
// was attached changes nothing: the media stays where it was, and nothing is held.
func TestForgedDgramAttachChangesNothing(t *testing.T) {
	t.Parallel()
	w := newRelayedCall(t, nil, withDatagrams, withDatagrams)
	stop := make(chan struct{})
	defer close(stop)
	go w.talk(stop)
	waitFor(t, 15*time.Second, "media through a datagram circuit", func() bool { return w.relay.rt.RelayStats().Forwarded.Load() > 50 })

	// the callee answers a frame that names a circuit it holds, and none other (no answer to what it
	// does not know: a reflection of a forged frame): what reaches the caller from here on counts
	seenBefore := w.caller.rt.DgramAttachesSeen()
	for _, a := range []frame.DgramAttach{
		{PathID: 0, CID: 424242, MaxPayload: 1000}, // a circuit nobody offered
		{PathID: 77, CID: 1, MaxPayload: 1000},     // a path the session has not
		{PathID: 0, CID: 1, MaxPayload: 1},         // a small room for a circuit that may exist, once attached already
	} {
		if err := w.session.SendControl(frame.TypeDgramAttach, 0, a.Append(nil)); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(500 * time.Millisecond)
	if n := w.callee.rt.HeldDatagramCircuits(); n != 0 {
		t.Fatalf("%d circuits held after forged frames", n)
	}
	if n := w.caller.rt.DgramAttachesSeen(); n != seenBefore {
		t.Fatalf("the callee answered %d forged DGRAM_ATTACH frames", n-seenBefore)
	}
	before, fwd := w.count(), w.relay.rt.RelayStats().Forwarded.Load()
	waitFor(t, 10*time.Second, "media still on the datagram circuit", func() bool {
		return w.count() > before+50 && w.relay.rt.RelayStats().Forwarded.Load() > fwd+50
	})
}

// A node holds a datagram circuit only for a node it has a live session with that offers the feature.
func TestDatagramCircuitIsHeldOnlyForASessionPeer(t *testing.T) {
	t.Parallel()
	w := newRelayedCall(t, nil, withDatagrams, withDatagrams)
	waitFor(t, 10*time.Second, "the session in the callee's table", func() bool {
		return w.callee.rt.MayHoldDatagrams(w.caller.id.NodeID[:])
	})
	if w.callee.rt.MayHoldDatagrams(make([]byte, 32)) || w.callee.rt.MayHoldDatagrams([]byte{1, 2, 3}) {
		t.Fatal("a circuit is held for a node the callee has no session with, or for an ID of the wrong length")
	}
}

// The caller does not offer the feature: nothing is held for it.
func TestDatagramCircuitIsNotHeldForAPeerWithoutTheFeature(t *testing.T) {
	t.Parallel()
	w := newRelayedCall(t, nil, nil, withDatagrams)
	time.Sleep(time.Second)
	if w.callee.rt.MayHoldDatagrams(w.caller.id.NodeID[:]) {
		t.Fatal("a circuit is held for a node that did not offer relay-datagram")
	}
}
