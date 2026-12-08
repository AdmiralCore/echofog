package node

import (
	"net/netip"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/mux"
)

// A node without a listener gives its addresses to a contact the user keeps or a member of a shared
// space, as the application says; with nobody to ask, to accepted contacts only.
func TestDirectPeerOfAClientWithoutAListener(t *testing.T) {
	t.Parallel()
	contact, member, stranger := [32]byte{1}, [32]byte{2}, [32]byte{3}
	accepted := func(n [32]byte) bool { return n == contact }
	r := &Runtime{}
	r.protectFn.Store(&accepted)
	for name, tc := range map[string]struct {
		peer func([32]byte) bool
		node [32]byte
		want bool
	}{
		"a contact, nobody to ask":     {nil, contact, true},
		"a member, nobody to ask":      {nil, member, false},
		"a member, the app says so":    {func(n [32]byte) bool { return n == member }, member, true},
		"a stranger, the app says no":  {func(n [32]byte) bool { return n == member }, stranger, false},
		"a contact the app takes back": {func([32]byte) bool { return false }, contact, false},
	} {
		r.cfg.Direct.Peer = tc.peer
		if got := r.directContact(tc.node); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

type addrCarrier struct {
	mux.Carrier
	pa netip.AddrPort
}

func (c addrCarrier) PeerAddr() netip.AddrPort { return c.pa }

// The PEER_ADDR of a circuit this node opened to add a path is remembered like that of the first.
func TestPeerAddrOfACarrier(t *testing.T) {
	t.Parallel()
	want := netip.MustParseAddrPort("203.0.113.5:61000")
	if got := peerAddrOf(addrCarrier{pa: want}); got != want {
		t.Fatalf("%v, want %v", got, want)
	}
	if got := peerAddrOf(struct{ mux.Carrier }{}); got.IsValid() {
		t.Fatalf("a carrier without PEER_ADDR gave %v", got)
	}
}
