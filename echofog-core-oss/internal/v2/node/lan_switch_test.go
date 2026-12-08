package node_test

import (
	"net/netip"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// pathsOf counts the paths of a kind in the sessions of a with b.
func pathsOf(a, b *ordinaryPC, kind mux.PathKind) (n int) {
	for _, est := range node.TableSessions(a.rt) {
		if est.Peer.DeviceID == [32]byte(b.id.DeviceID) {
			n += len(est.Session.PathsOfKind(kind))
		}
	}
	return n
}

// "Relay only" promises no direct way: a session that has no other path than the local one is closed and brought up
// anew through the relay.
func TestLANOnlySessionComesUpThroughTheRelayWithRelayOnly(t *testing.T) {
	a, b, _, toB, sidA, _ := movedToLAN(t)
	for _, est := range node.TableSessions(a.rt) {
		for _, id := range est.Session.PathsOfKind(mux.PathRelay) {
			if est.Peer.DeviceID == [32]byte(b.id.DeviceID) {
				if err := est.Session.AbandonPath(id, 0); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	waitFor(t, 5*time.Second, "the local path is the only one", func() bool {
		return pathsOf(a, b, mux.PathRelay) == 0 && pathsOf(b, a, mux.PathRelay) == 0
	})

	a.rt.SetCallRoute(route.Relay)
	waitFor(t, 20*time.Second, "a new session through the relay", func() bool {
		va, sid := via(a, b)
		return va == node.ViaRelay && sid != sidA
	})
	time.Sleep(8 * time.Second) // the other side has had its turn to dial over the network (it waits 5 s)
	if an, bn := pathsOf(a, b, mux.PathDirect), pathsOf(b, a, mux.PathDirect); an+bn != 0 {
		t.Fatalf("direct paths with relay only: %d here, %d there", an, bn)
	}
	letter(t, a, b, "after the choice")
	waitFor(t, 20*time.Second, "the letter after the choice", toB.has("after the choice"))
}

// Power saving counts from the moment it is switched, not from the start of the node: on, the beacons and the listener
// are gone; off, they are back.
func TestLANFollowsPowerSavingSwitchedOnTheRun(t *testing.T) {
	a := newPC(t, false, asBuilt, func(c *node.Config) { c.Profile.LowPower = true })
	b := newPC(t, false, asBuilt)
	a.marked.Store(true)
	talkingOverRelay(t, a, b)
	seg := &segment{conns: map[netip.AddrPort]*segConn{}}
	a.startLAN(t, seg, b, "192.168.7.10", 1)
	sockets := func() int {
		seg.mu.Lock()
		defer seg.mu.Unlock()
		return len(seg.conns)
	}
	looks := func() bool { return sockets() > 0 && a.lanMask(t) && a.opened.Load() > a.closed.Load() }
	quiet := func() bool { return sockets() == 0 && !a.lanMask(t) && a.opened.Load() == a.closed.Load() }

	for range 2 {
		a.rt.SetLowPower(false)
		waitFor(t, 10*time.Second, "the search runs", looks)
		a.rt.SetLowPower(true)
		waitFor(t, 10*time.Second, "the search is gone", quiet)
	}
}
