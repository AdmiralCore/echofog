package cards

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// auto-lan.md §5.3: the LAN masking key is in the peer card only, never in the card the DHT carries nor in an invitation.
func TestLANMaskIsInThePeerCardOnly(t *testing.T) {
	m := newMaterial(t)
	b, err := New(baseConfig(t, m, newMapKV(), newFakeClock()))
	if err != nil {
		t.Fatal(err)
	}
	k := keys.New(keys.X25519, make([]byte, 32))
	k[1] = 9
	if changed, err := b.SetLANMask(k); err != nil || !changed {
		t.Fatalf("set: %v %v", changed, err)
	}
	if changed, _ := b.SetLANMask(k); changed {
		t.Fatal("the same key again is not a change")
	}
	has := func(c *IssuedCard, err error) bool {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return verifyBytes(t, c.Envelope, b.clk.Now()).Body.GetLanMask() != nil
	}
	if !has(b.Current(t.Context(), objects.ScopePeer)) {
		t.Fatal("the peer card has no LAN key")
	}
	if has(b.Current(t.Context(), objects.ScopePublic)) {
		t.Fatal("the public card carries the LAN key")
	}
	if has(b.IssueInvite(t.Context(), InviteOptions{InviteID: make([]byte, inviteIDLen)})) {
		t.Fatal("an invitation carries the LAN key")
	}
	if changed, err := b.SetLANMask(nil); err != nil || !changed || has(b.Current(t.Context(), objects.ScopePeer)) {
		t.Fatalf("the key was not taken out: %v %v", changed, err)
	}
}
