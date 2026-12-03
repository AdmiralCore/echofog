package relay

import (
	"net/netip"
	"testing"
)

// A peer whose address is not known is not one more source of an address nobody has: if it were, they
// would all share one budget and the first 32 circuits would shut out the rest of the relay.
func TestUnknownSourcesDoNotShareAPerIPBudget(t *testing.T) {
	s := NewServer(ServerConfig{Limits: Limits{PerIP: 2, PerSession: 100, Total: 100}})
	for i := 0; i < 10; i++ {
		p := Peer{SID: [16]byte{byte(i + 1)}} // no Remote
		if !s.reserveRequester(p, ModeStream) {
			t.Fatalf("the %dth peer without an address was refused by the per-IP limit", i+1)
		}
	}
	// peers with addresses are counted as before
	a := netip.MustParseAddrPort("203.0.113.1:4000")
	for i := 0; i < 2; i++ {
		if !s.reserveRequester(Peer{SID: [16]byte{0xA0, byte(i)}, Remote: a}, ModeStream) {
			t.Fatalf("circuit %d of one address refused", i+1)
		}
	}
	if s.reserveRequester(Peer{SID: [16]byte{0xA1}, Remote: a}, ModeStream) {
		t.Fatal("a third circuit of one address was taken")
	}
	if !s.reserveRequester(Peer{SID: [16]byte{0xA2}, Remote: netip.MustParseAddrPort("203.0.113.2:4000")}, ModeStream) {
		t.Fatal("another address has to have a budget of its own")
	}
}
