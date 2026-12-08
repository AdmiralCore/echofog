package node

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// Whom a node calls back after a change of the network (netcalls.go): contacts only, on a session of
// its own identity, a bounded number, the latest first, and not for ever.
func TestOnlyContactsOfTheOwnIdentityAreRemembered(t *testing.T) {
	t.Parallel()
	own, other := throwaway(t), throwaway(t)
	clk := &fakeClock{now: time.Unix(1_800_000_000, 0)}
	r := &Runtime{carrierClock: clk, identity: Identity{DeviceID: DeviceID(own.Device.ID())}}
	contacts := func(n [32]byte) bool { return n[0] != 0xff }
	r.protectFn.Store(&contacts)
	lost := func(local *identity.Device, account, device byte) {
		r.rememberLost(&session.Established{Session: &mux.Session{}, Local: session.LocalIdentity{Device: local},
			Peer: peerCardOf(account, device)})
	}

	lost(own.Device, 0xff, 1) // not a contact
	lost(other.Device, 1, 2)  // a throwaway identity of ours
	talked := map[[32]byte]time.Time{{1}: clk.now, {0xff}: clk.now}
	all := func() []DeviceID { return r.toCall(nil, talked, nil, lostMax) }
	if got := all(); len(got) != 0 {
		t.Fatalf("a stranger or a throwaway session is called back: %x", got)
	}

	for i := byte(1); i <= lostMax+3; i++ {
		lost(own.Device, 1, i)
		clk.now = clk.now.Add(time.Second)
	}
	if n := len(r.lost.seen); n != lostMax {
		t.Fatalf("%d peers remembered, want at most %d", n, lostMax)
	}
	talked[[32]byte{1}] = clk.now
	got := r.toCall(nil, talked, nil, callBudget)
	if len(got) != callBudget {
		t.Fatalf("%d peers to call, want %d", len(got), callBudget)
	}
	for i, d := range got {
		if want := byte(lostMax + 3 - i); d[0] != want {
			t.Fatalf("call %d goes to peer %d, want %d: the latest first", i, d[0], want)
		}
	}

	clk.now = clk.now.Add(lostKeep + time.Second)
	if got := all(); len(got) != 0 || len(r.lost.seen) != 0 {
		t.Fatalf("%d peers still remembered after %s", len(r.lost.seen), lostKeep)
	}
}

func throwaway(t *testing.T) *identity.Throwaway {
	t.Helper()
	tw, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tw.Destroy)
	return tw
}

func peerCardOf(account, device byte) *handshake.CardInfo {
	return &handshake.CardInfo{NodeID: [32]byte{account}, DeviceID: [32]byte{device}}
}
