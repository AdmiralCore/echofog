package node_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/punch"
)

// meetRig: B has no listener and holds a session with its anchor R only; A has no listener either,
// holds no session at all and can dial R by address.
type meetRig struct {
	r      *reachRelay
	a, b   *reachClient
	anchor objects.Anchor
	card   *objects.Card
	pass   []byte
	meet   []byte
	events chan node.Event
}

func newMeetRig(t *testing.T) *meetRig { return newMeetRigWith(t, nil, nil) }

// newMeetRigWith is newMeetRig with changes to A's and B's configuration.
func newMeetRigWith(t *testing.T, mutA, mutB func(*node.Config)) *meetRig {
	t.Helper()
	q := newCarrierQueue()
	rn := newTestNodeFull(t, cards.Visible, true, []carrier.Listener{q}, nil, func(cc *cards.Config) {
		cc.Flags |= objects.FlagRelay
		cc.Listeners = []cards.Listener{{Suite: objects.SuiteReality2TCP, Host: "203.0.113.10", Port: 443,
			SNI: "example.com", Mask: cc.Listeners[0].Mask}}
	}, func(c *node.Config) { c.Profile.Roles, c.Chat = []node.Role{node.RoleRelay}, true })
	rn.start(t)
	g := &meetRig{r: &reachRelay{testNode: rn, queue: q}, events: make(chan node.Event, 64)}
	g.b = newReachClientMut(t, mutB)
	g.b.join(t, g.r)

	reg := carrier.NewRegistry()
	reg.RegisterDialer(objects.SuiteReality2TCP, &pairDialer{target: q})
	g.a = &reachClient{}
	g.a.testNode = newTestNodeFull(t, cards.Hidden, false, nil, node.EventFunc(func(e node.Event) {
		if e.Kind == node.EventMeetSecretStale {
			g.events <- e
		}
	}), func(cc *cards.Config) { cc.Listeners = nil }, func(cfg *node.Config) {
		m, err := access.New(access.Config{KV: cfg.Store.Store(access.Namespace), Cards: cfg.Cards, NoListener: true})
		if err != nil {
			t.Fatalf("access without a listener: %v", err)
		}
		g.a.mgr, cfg.Access, cfg.Chat, cfg.Registry = m, m, true, reg
		if mutA != nil {
			mutA(cfg)
		}
	})
	t.Cleanup(g.a.mgr.Close)
	g.a.start(t)

	card := g.r.peerCard(t)
	addr := card.Addrs()[0]
	g.anchor = objects.Anchor{Node: card.NodeID, Addrs: card.Addrs()[:1], Operator: objects.OperatorOurs}
	copy(g.anchor.HS[:], card.Body.GetHsKey()[1:])
	copy(g.anchor.MaskKey[:], card.MaskKeys()[addr.GetMask()-1].GetKey()[1:])

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	minted, err := g.b.mgr.Mint(ctx, access.MintOptions{})
	if err != nil {
		t.Fatalf("a pass: %v", err)
	}
	if g.card, err = objects.VerifyCard(minted.Card, time.Now()); err != nil {
		t.Fatalf("the card of the pass: %v", err)
	}
	g.pass = minted.Secret
	if g.meet, err = g.b.rt.MeetSecret(); err != nil || len(g.meet) != 16 {
		t.Fatalf("the meeting secret: %d bytes, %v", len(g.meet), err)
	}
	g.b.rt.KickReachRegisterForTest()
	waitFor(t, 20*time.Second, "the anchor holds the meeting ID", func() bool {
		return g.b.rt.HoldsRendezvousForTest(punch.RendezvousID(g.meet, punch.Day(time.Now())))
	})
	return g
}

func (g *meetRig) dial(meet []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, _, err := g.a.rt.Session(ctx, g.b.id.DeviceID, node.DialOpt{Card: g.card, AccessSecret: g.pass,
		ViaRelay: true, Explicit: true, MeetSecret: meet, Anchors: []objects.Anchor{g.anchor}})
	return err
}

// A reaches B through B's anchor, which A had no session with, on the ID of B's meeting secret.
func TestMeetThroughTheAnchorOfAPeer(t *testing.T) {
	t.Parallel()
	g := newMeetRig(t)
	if err := g.dial(g.meet); err != nil {
		t.Fatalf("A -> R -> B by the anchor of B: %v", err)
	}
	select {
	case e := <-g.events:
		t.Fatalf("a dial that worked asked for a fresh secret: %+v", e)
	default:
	}
}

// A node without the secret builds no chain, and the application hears that a fresh one is needed.
func TestMeetWithoutTheSecretBuildsNoChain(t *testing.T) {
	t.Parallel()
	g := newMeetRig(t)
	if err := g.dial(bytes.Repeat([]byte{7}, 16)); err == nil {
		t.Fatal("a chain was built without the meeting secret")
	}
	select {
	case e := <-g.events:
		if e.Contact != g.b.id.NodeID {
			t.Fatalf("the event names %x", e.Contact[:4])
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no event about a stale meeting secret")
	}
}

// The card read at an address of an anchor is taken only if it is the node and the key named.
func TestMeetTakesNoOtherNodeAtTheAddressOfAnAnchor(t *testing.T) {
	t.Parallel()
	g := newMeetRig(t)
	good := g.anchor
	for name, bad := range map[string]func(*objects.Anchor){
		"node": func(a *objects.Anchor) { a.Node[0] ^= 1 },
		"key":  func(a *objects.Anchor) { a.HS[0] ^= 1 },
	} {
		g.anchor = good
		bad(&g.anchor)
		if err := g.dial(g.meet); err == nil {
			t.Fatalf("a card of another %s was dialed as the anchor", name)
		}
	}
}
