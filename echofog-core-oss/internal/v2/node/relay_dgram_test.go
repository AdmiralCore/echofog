package node_test

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/node"
)

func withDatagrams(c *node.Config) { c.Features = node.AppFeatures() }

// Two clients that both offer relay-datagram move the media of a relayed call onto a datagram circuit:
// the relay forwards it as RELAY_DGRAM, and the call hears it all the same.
func TestRelayedMediaTravelsOnADatagramCircuit(t *testing.T) {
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
