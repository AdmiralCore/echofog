package node

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/session"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// Of the cards sessions are dialed with only the public card of a server that keeps mail goes into the
// book: what a user's node, a card of a narrower scope or a node that only called us showed stays in
// its session.
func TestOnlyThePublicCardOfAMailServerDialedWithIsKept(t *testing.T) {
	for _, c := range []struct {
		name        string
		role, flags uint32
		scope       objects.Scope
		side        session.Role
		kept        bool
	}{
		{"a server with mail", objects.RoleServer, objects.FlagMailbox, objects.ScopePublic, session.RoleInitiator, true},
		{"a volunteer", objects.RoleUser, objects.FlagMailbox, objects.ScopePublic, session.RoleInitiator, false},
		{"a server without mail", objects.RoleServer, objects.FlagRelay, objects.ScopePublic, session.RoleInitiator, false},
		{"a card for peers only", objects.RoleServer, objects.FlagMailbox, objects.ScopePeer, session.RoleInitiator, false},
		{"a node that dialed us", objects.RoleServer, objects.FlagMailbox, objects.ScopePublic, session.RoleResponder, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			tw, err := identity.NewThrowaway()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(tw.Destroy)
			devices, err := tw.DeviceList(1, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			builder, err := cards.New(cards.Config{Account: tw.Account.Public(), Device: tw.Device,
				HsKey: tw.Device.Handshake().Public(), L1Suites: []uint32{1}, Role: c.role, Flags: c.flags,
				Devices: devices, Visibility: cards.Visible,
				Listeners: []cards.Listener{
					{Suite: objects.SuiteNoise3, Host: "203.0.113.7", Port: 443, Mask: tw.Device.Masking().Public()},
					// a public card names only a covered listener
					{Suite: objects.SuiteReality2QUIC, Host: "203.0.113.7", Port: 443, SNI: "example.com", Mask: tw.Device.Masking().Public()},
				}})
			if err != nil {
				t.Fatal(err)
			}
			card, err := builder.Current(context.Background(), c.scope)
			if err != nil {
				t.Fatal(err)
			}
			verified, err := objects.VerifyCard(card.Envelope, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			st, err := store.Open(store.Options{Dir: t.TempDir(), Key: tw.Account.StorageKey()})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			book, err := session.OpenCardBookAt(st.Store(session.CardsNamespace), time.Now)
			if err != nil {
				t.Fatal(err)
			}
			r := &Runtime{cardBook: book, log: slog.Default()}
			r.keepAnchorCard(&session.Established{Role: c.side}, verified)
			if got := book.Latest(verified.DeviceID) != nil; got != c.kept {
				t.Fatalf("kept %v, want %v", got, c.kept)
			}
		})
	}
}
