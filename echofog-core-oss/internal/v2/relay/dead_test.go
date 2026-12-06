package relay

import (
	"net/netip"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/objects"
)

func wideOf(s string) []netip.Prefix { return []netip.Prefix{WideOf(netip.MustParseAddr(s))} }

// A relay that just died is not chosen again, a relay of its /16 comes last, and after the cooldown
// it is a candidate again.
func TestDeadRelayIsPenalisedAndItsNetworkComesLast(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	var d DeadSet
	d.Mark(nid(1), nid(1), wideOf("20.1.1.1"), now)
	cands := []Candidate{
		{Node: nid(1), Device: nid(1), Flags: objects.FlagRelay, Connected: true, Wide: wideOf("20.1.1.1")},
		{Node: nid(2), Device: nid(2), Flags: objects.FlagRelay, Connected: true, Wide: wideOf("20.1.9.9")}, // same /16
		{Node: nid(3), Device: nid(3), Flags: objects.FlagRelay, Connected: true, Wide: wideOf("30.1.1.1")},
	}
	// the dead one was the relay of the last session: "common" must not bring it back first
	common := map[[32]byte]struct{}{nid(1): {}}
	ex, avoid := d.Active(now.Add(time.Second))
	got := ChooseAvoid(cands, common, ex, avoid, nil)
	if len(got) != 3 || got[0].Node != nid(3) || got[1].Node != nid(2) || got[2].Node != nid(1) {
		t.Fatalf("got %v, want relay 3, then 2 (same /16 as the dead one), then the dead one", got)
	}
	// the dead relay is the only one: still better than none
	got = ChooseAvoid(cands[:1], nil, ex, avoid, nil)
	if len(got) != 1 || got[0].Node != nid(1) {
		t.Fatalf("with no other relay got %v", got)
	}
	ex, avoid = d.Active(now.Add(DeadCooldown + time.Second))
	if len(ex) != 0 || len(avoid) != 0 {
		t.Fatal("the dead relay is not forgiven after the cooldown")
	}
}
