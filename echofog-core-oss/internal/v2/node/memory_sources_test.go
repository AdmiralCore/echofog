package node_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/chat"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// publicServer is a server whose card says it relays; with serves it does so indeed.
func publicServer(t *testing.T, q *carrierQueue, serves bool) *testNode {
	t.Helper()
	var roles []node.Role
	if serves {
		roles = []node.Role{node.RoleRelay}
	}
	n := newTestNodeFull(t, cards.Visible, true, []carrier.Listener{q}, nil,
		func(c *cards.Config) { c.Role = objects.RoleServer; c.Flags |= objects.FlagRelay },
		func(c *node.Config) { c.Profile = node.Profile{Platform: node.PlatformServer, Roles: roles} })
	n.start(t)
	return n
}

// hiddenClient is a node with no listener: it registers at the relays it dials.
func hiddenClient(t *testing.T, mutate func(*node.Config)) *testNode {
	t.Helper()
	var mgr *access.Manager
	a := newTestNodeFull(t, cards.Hidden, false, nil, nil, func(cc *cards.Config) { cc.Listeners = nil }, func(c *node.Config) {
		m, err := access.New(access.Config{KV: c.Store.Store(access.Namespace), Cards: c.Cards, NoListener: true})
		if err != nil {
			t.Fatalf("access without a listener: %v", err)
		}
		mgr, c.Access = m, m
		if mutate != nil {
			mutate(c)
		}
	})
	t.Cleanup(mgr.Close)
	a.start(t)
	return a
}

func waitOwnServer(t *testing.T, a *testNode, device [32]byte) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if got := a.rt.OwnServers(); len(got) == 1 && got[device] == "relay" {
			return
		} else if time.Now().After(end) {
			t.Fatalf("the servers of the dialer: %v", got)
		}
	}
}

// A relay this node has registered at is one of its own servers, to be remembered. The node on the
// other end of the same session has registered nowhere, and has none.
func TestOwnServersAreTheRelaysThisNodeRegisteredAt(t *testing.T) {
	t.Parallel()
	q := newCarrierQueue()
	relayNode := publicServer(t, q, true)
	a := hiddenClient(t, nil)
	dialTo(t, a, relayNode, q)
	waitOwnServer(t, a, [32]byte(relayNode.id.DeviceID))
	if other := relayNode.rt.OwnServers(); len(other) != 0 {
		t.Fatalf("the servers of the dialed one: %v", other)
	}
}

// A server with a session that took no registration is not one: what its card says is not enough.
func TestOwnServersHoldNoServerThatTookNoRegistration(t *testing.T) {
	t.Parallel()
	q := newCarrierQueue()
	server := publicServer(t, q, false)
	a := hiddenClient(t, nil)
	dialTo(t, a, server, q)
	time.Sleep(2 * time.Second)
	if got := a.rt.OwnServers(); len(got) != 0 {
		t.Fatalf("the servers of the dialer: %v", got)
	}
}

// The device of a person is not remembered, though it relays: its address is not for keeping.
func TestOwnServersHoldNoDeviceOfAPerson(t *testing.T) {
	t.Parallel()
	q := newCarrierQueue()
	friend := newTestNodeFull(t, cards.Visible, true, []carrier.Listener{q}, nil,
		func(c *cards.Config) { c.Flags |= objects.FlagRelay },
		func(c *node.Config) {
			c.Profile = node.Profile{Platform: node.PlatformDesktop, Roles: []node.Role{node.RoleRelay}}
		})
	a := hiddenClient(t, nil)
	friend.start(t)
	dialTo(t, a, friend, q)
	time.Sleep(2 * time.Second)
	if got := a.rt.OwnServers(); len(got) != 0 {
		t.Fatalf("the servers of the dialer: %v", got)
	}
}

type membersOf struct {
	chat.MemberHandler
	account *atomic.Pointer[[32]byte]
}

func (m membersOf) Member(pub [32]byte) bool {
	p := m.account.Load()
	return p != nil && *p == pub
}

// The server of a contact, or of a member of a shared group, is not one of them though it took the
// registration: it is the way to a person.
func TestOwnServersHoldNoServerOfAContactOrAMember(t *testing.T) {
	t.Parallel()
	for _, who := range []string{"contact", "member"} {
		t.Run(who, func(t *testing.T) {
			t.Parallel()
			q := newCarrierQueue()
			theirs := publicServer(t, q, true)
			var contacts atomic.Pointer[[][32]byte]
			var member atomic.Pointer[[32]byte]
			a := hiddenClient(t, func(c *node.Config) {
				c.ChatContacts = func() [][32]byte {
					if p := contacts.Load(); p != nil {
						return *p
					}
					return nil
				}
				c.ChatMembers = membersOf{account: &member}
			})
			dialTo(t, a, theirs, q)
			waitOwnServer(t, a, [32]byte(theirs.id.DeviceID))
			peer, _, err := a.rt.Session(context.Background(), theirs.id.DeviceID, node.DialOpt{})
			if err != nil {
				t.Fatal(err)
			}
			if who == "contact" {
				contacts.Store(&[][32]byte{peer.Card.NodeID})
			} else {
				pub := [32]byte(peer.Card.Account.Key())
				member.Store(&pub)
			}
			if got := a.rt.OwnServers(); len(got) != 0 {
				t.Fatalf("the server of a %s: %v", who, got)
			}
		})
	}
}
