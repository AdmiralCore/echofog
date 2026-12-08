package node_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/punch"
	"github.com/echofog/echofog-core/internal/v2/relay"
	"github.com/echofog/echofog-core/internal/v2/service"
)

// ---- a relay and nodes without a listener ---------------------------------------------------------

type reachRelay struct {
	*testNode
	queue *carrierQueue
}

func newReachRelay(t *testing.T, mutate func(*node.Config)) *reachRelay {
	t.Helper()
	q := newCarrierQueue()
	n := newTestNodeFull(t, cards.Visible, true, []carrier.Listener{q}, nil, func(cc *cards.Config) { cc.Flags |= objects.FlagRelay }, func(c *node.Config) {
		c.Profile.Roles = []node.Role{node.RoleRelay}
		c.Chat = true
		if mutate != nil {
			mutate(c)
		}
	})
	n.start(t)
	return &reachRelay{testNode: n, queue: q}
}

type reachClient struct {
	*testNode
	mgr *access.Manager
}

// newReachClient is a node without a listener whose passes live in its own access manager.
func newReachClient(t *testing.T) *reachClient {
	t.Helper()
	return newReachClientWith(t, nil)
}

// newReachClientWith is newReachClient with its access manager told what accepted says.
func newReachClientWith(t *testing.T, accepted func([32]byte) bool) *reachClient {
	t.Helper()
	return buildReachClient(t, accepted, nil)
}

// newReachClientMut is newReachClient with changes to its configuration.
func newReachClientMut(t *testing.T, mut func(*node.Config)) *reachClient {
	t.Helper()
	return buildReachClient(t, nil, mut)
}

func buildReachClient(t *testing.T, accepted func([32]byte) bool, mut func(*node.Config)) *reachClient {
	t.Helper()
	c := &reachClient{}
	c.testNode = newTestNodeFull(t, cards.Hidden, false, nil, nil,
		func(cc *cards.Config) { cc.Listeners = nil },
		func(cfg *node.Config) {
			m, err := access.New(access.Config{KV: cfg.Store.Store(access.Namespace), Cards: cfg.Cards, NoListener: true,
				Accepted: accepted})
			if err != nil {
				t.Fatalf("access without a listener: %v", err)
			}
			c.mgr, cfg.Access, cfg.Chat = m, m, true
			if mut != nil {
				mut(cfg)
			}
		})
	t.Cleanup(c.mgr.Close)
	c.start(t)
	return c
}

// join opens the client's session to the relay and waits until the relay holds it.
func (c *reachClient) join(t *testing.T, r *reachRelay) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	before := len(r.rt.Status().Sessions)
	pair := memcarrier.NewQUIC()
	r.queue.push(pair.Server)
	if _, _, err := c.rt.Session(ctx, r.id.DeviceID, node.DialOpt{Card: r.peerCard(t), Carrier: pair.Client}); err != nil {
		t.Fatalf("join the relay: %v", err)
	}
	waitFor(t, 10*time.Second, "the relay holds the session", func() bool { return len(r.rt.Status().Sessions) > before })
}

func openLink(t *testing.T, link string) (*objects.Card, []byte) {
	t.Helper()
	l, err := objects.ParseLink(link)
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	card, err := l.Verify(time.Now())
	if err != nil {
		t.Fatalf("link card: %v", err)
	}
	return card, l.Secret
}

func dialPass(c *reachClient, owner *reachClient, card *objects.Card, secret []byte, explicit bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, _, err := c.rt.Session(ctx, owner.id.DeviceID, node.DialOpt{Card: card, AccessSecret: secret, Explicit: explicit})
	return err
}

// registerAs registers the ID at the relay in the name of a node, as a holder of a shared secret can.
func registerAs(t *testing.T, c *reachClient, r *reachRelay, id [32]byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, sess, err := c.rt.Session(ctx, r.id.DeviceID, node.DialOpt{})
	if err != nil {
		t.Fatalf("session to the relay: %v", err)
	}
	_, err = relay.RegisterIDs(ctx, func(ctx context.Context) (*mux.Stream, error) {
		return sess.OpenStream(ctx, service.Relay, 2)
	}, [][32]byte{id}, punch.Day(time.Now()))
	if err != nil {
		t.Fatalf("register: %v", err)
	}
}

// ---- the client side of the bound rendezvous (W3) ---------------------------------------------------

// Another holder of a posted link registers its ID too: the link still reaches its owner, because
// the dialer names the node it means (CONNECT.expect).
func TestReachLinkReachesItsOwnerPastASquatter(t *testing.T) {
	t.Parallel()
	r := newReachRelay(t, nil)
	squatter, owner, caller := newReachClient(t), newReachClient(t), newReachClient(t)
	for _, c := range []*reachClient{squatter, owner, caller} {
		c.join(t, r)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	link, _, err := owner.rt.ReachLink(ctx)
	if err != nil {
		t.Fatalf("the owner's link: %v", err)
	}
	card, secret := openLink(t, link)
	registerAs(t, squatter, r, punch.RendezvousID(secret, punch.Day(time.Now())))

	if err := dialPass(caller, owner, card, secret, true); err != nil {
		t.Fatalf("the link does not reach its owner past another registrant: %v", err)
	}
}

// At a relay that does not offer bound-rendezvous a shared secret is not used at all: neither
// registered nor dialed. A personal pass works there as before.
func TestReachSharedSecretNeedsABoundRelay(t *testing.T) {
	t.Parallel()
	r := newReachRelay(t, node.OldRelayForTest)
	owner, caller := newReachClient(t), newReachClient(t)
	owner.join(t, r)
	caller.join(t, r)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, _, err := owner.rt.ReachLink(ctx); !errors.Is(err, node.ErrLinkNotRegistered) {
		t.Fatalf("a link was handed out through an old relay: %v", err)
	}
	in, err := owner.mgr.StandingInvite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	card, secret := openLink(t, in.Link)
	if n := r.rt.RelayRegistrationsForTest(owner.id.NodeID); n != 0 {
		t.Fatalf("a shared secret was registered at an old relay: %d IDs", n)
	}
	// even if the ID is at the relay, the dialer does not use it there
	registerAs(t, owner, r, punch.RendezvousID(secret, punch.Day(time.Now())))
	if err := dialPass(caller, owner, card, secret, true); err == nil {
		t.Fatal("a shared secret was dialed through an old relay")
	}

	// a personal pass is held by one other party only
	personal, err := owner.mgr.Grant(ctx, [32]byte(caller.id.NodeID), [32]byte(caller.id.DeviceID), true)
	if err != nil {
		t.Fatal(err)
	}
	owner.rt.KickReachRegisterForTest()
	waitFor(t, 20*time.Second, "the personal pass is registered at the old relay", func() bool {
		return r.rt.RelayRegistrationsForTest(owner.id.NodeID) > 1
	})
	if err := dialPass(caller, owner, owner.peerCard(t), personal.Secret, false); err != nil {
		t.Fatalf("a personal pass through an old relay: %v", err)
	}
}

// A node's registrations at the relay end with its session: they do not stay until the day ends.
func TestReachRegistrationsEndWithTheSession(t *testing.T) {
	t.Parallel()
	r := newReachRelay(t, nil)
	owner := newReachClient(t)
	owner.join(t, r)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, _, err := owner.rt.ReachLink(ctx); err != nil {
		t.Fatalf("the link: %v", err)
	}
	who := owner.id.NodeID
	if r.rt.RelayRegistrationsForTest(who) == 0 {
		t.Fatal("nothing is registered")
	}
	if err := owner.rt.Stop(ctx); err != nil {
		t.Fatalf("stop: %v", err)
	}
	// A relay that only lost the paths keeps the session for the grace of a repair (a minute), and
	// the registrations with it: the node would not register again on a repaired session. They end
	// when the session does.
	waitFor(t, 100*time.Second, "the relay drops the registrations of a node that left", func() bool {
		return r.rt.RelayRegistrationsForTest(who) == 0
	})
}
