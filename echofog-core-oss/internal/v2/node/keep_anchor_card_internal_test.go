package node

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/clock"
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
	t.Parallel()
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
			r, book, verified := dialedCard(t, c.role, c.flags, c.scope)
			r.keepAnchorCard(&session.Established{Role: c.side}, verified)
			if got := book.Latest(verified.DeviceID) != nil; got != c.kept {
				t.Fatalf("kept %v, want %v", got, c.kept)
			}
		})
	}
}

// dialedCard is a runtime with an empty card book, and a verified card of another node with the given
// role, flags and scope.
func dialedCard(t *testing.T, role, flags uint32, scope objects.Scope) (*Runtime, *session.CardBook, *objects.Card) {
	t.Helper()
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
		HsKey: tw.Device.Handshake().Public(), L1Suites: []uint32{1}, Role: role, Flags: flags,
		Devices: devices, Visibility: cards.Visible,
		Listeners: []cards.Listener{
			{Suite: objects.SuiteNoise3, Host: "203.0.113.7", Port: 443, Mask: tw.Device.Masking().Public()},
			// a public card names only a covered listener
			{Suite: objects.SuiteReality2QUIC, Host: "203.0.113.7", Port: 443, SNI: "example.com", Mask: tw.Device.Masking().Public()},
		}})
	if err != nil {
		t.Fatal(err)
	}
	card, err := builder.Current(context.Background(), scope)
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
	clk, err := clock.New(clock.Config{})
	if err != nil {
		t.Fatal(err)
	}
	return &Runtime{cardBook: book, log: slog.Default(), clock: clk}, book, verified
}

// A card the record of a member carries is taken only when it is the public card of a server that
// keeps mail, however right its node ID and handshake key: nothing else a node showed to some enters
// the book of another through a record.
func TestOnlyThePublicCardOfAMailServerIsTakenFromARecord(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name        string
		role, flags uint32
		scope       objects.Scope
		taken       bool
	}{
		{"a server with mail", objects.RoleServer, objects.FlagMailbox, objects.ScopePublic, true},
		{"a volunteer", objects.RoleUser, objects.FlagMailbox, objects.ScopePublic, false},
		{"a server without mail", objects.RoleServer, objects.FlagRelay, objects.ScopePublic, false},
		{"a card for peers only", objects.RoleServer, objects.FlagMailbox, objects.ScopePeer, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, book, card := dialedCard(t, c.role, c.flags, c.scope)
			_, _, ok := r.namedRelay(card.NodeID, card.HsKey.Key(), card.Env.Raw)
			if kept := book.Latest(card.DeviceID) != nil; ok != c.taken || kept != c.taken {
				t.Fatalf("taken %v, kept %v, want %v", ok, kept, c.taken)
			}
		})
	}
}
