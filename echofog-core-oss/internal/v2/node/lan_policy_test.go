package node_test

import (
	"net/netip"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/lan"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	rp "github.com/echofog/echofog-core/internal/v2/routepolicy"
)

// A dial over the local address that a valid ack named is never cut by the country policy: the address is on
// the node's own link, so "foreign" means nothing, and a node without internet has no country at all
// (auto-lan.md §5.2, the target scenario of AUTO-1).
func TestLANDialIsNotCutByTheCountryPolicy(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		o    routeOpts
	}{
		{"own country unknown, wired", routeOpts{net: rp.NetWired, noLocal: true}},
		{"own country unknown, class unknown", routeOpts{net: rp.NetUnknown, noLocal: true}},
		{"mobile, own country unknown", routeOpts{net: rp.NetMobile, noLocal: true}},
		{"RU mobile", routeOpts{net: rp.NetMobile}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newRouteWorld(t, c.o)
			ev := lan.Event{Kind: lan.EventDial, Device: lan.DeviceID(w.b.id.DeviceID), Addr: netip.MustParseAddr("192.168.7.20"),
				Ports: []lan.PortSuite{{Suite: uint16(objects.SuiteNoise3), Port: 4321}}}
			node.LANDialCard(w.a.rt, w.ctx, ev, w.b.peerCard(t))
			if n := w.log.count(func(d dialCall) bool { return d.suite == objects.SuiteNoise3 && d.host == "192.168.7.20" }); n == 0 {
				t.Fatal("the dial over the local address never reached the carrier: the country policy cut it")
			}
		})
	}
}
