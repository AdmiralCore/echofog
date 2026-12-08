package node_test

import (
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
