package node

import (
	"net/netip"
	"slices"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/session"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// The network of an anchor is the one the session to it went to, not the one its card names: an operator cannot
// pass two of its servers off as two networks.
func TestAnchorsAreComparedByTheNetworkTheSessionWentTo(t *testing.T) {
	r, _, card := dialedCard(t, objects.RoleServer, objects.FlagMailbox, objects.ScopePublic) // its card names 203.0.113.7
	tw, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tw.Destroy)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Key: tw.Account.StorageKey()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	relays := [][32]byte{card.DeviceID, {2}}
	r.cfg = Config{Store: st, NoVolunteerAnchors: true, MailboxRelays: func() [][32]byte { return relays }}
	r.anchorBook.loaded = true // no signed list
	r.keepAnchorCard(&session.Established{Role: session.RoleInitiator}, card)
	dialed := func(device [32]byte, kind mux.PathKind, addr string) {
		r.samplePeer(&session.Established{Kind: kind, Peer: &handshake.CardInfo{DeviceID: device}, Remote: netip.MustParseAddrPort(addr)})
	}

	dialed(relays[0], mux.PathDirect, "198.18.1.1:443")
	dialed(relays[1], mux.PathDirect, "198.18.200.2:443")
	// a circuit and a local network say nothing of where the node is
	dialed(relays[1], mux.PathRelay, "192.0.2.1:443")
	dialed(relays[1], mux.PathDirect, "192.168.1.2:443")
	chooser := r.anchorChooser()
	if got := chooser.Choose(); len(got) != 2 || chooser.Diverse() || !r.anchorsShared.Load() {
		t.Fatalf("%d anchors, diverse %v", len(got), chooser.Diverse())
	}

	third := [32]byte{3}
	relays = append(relays, third)
	dialed(third, mux.PathDirect, "[2a01:4f8:1::3]:443")
	if got := chooser.Choose(); len(got) != 2 || !slices.Contains(got, third) || !chooser.Diverse() || r.anchorsShared.Load() {
		t.Fatalf("%x, diverse %v", got, chooser.Diverse())
	}
}
