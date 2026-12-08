package node_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// The timers of a dial reach the session: with a short silence limit and no keepalive it dies.
func TestDialOptTimersReachTheSession(t *testing.T) {
	w := newMailboxWorld(t)
	opt := w.dialOpts(t)([32]byte(w.m.id.DeviceID))
	opt.Timers = mux.Timers{KeepaliveMin: time.Hour, KeepaliveMax: time.Hour, PathDead: 300 * time.Millisecond,
		NoPathGrace: 200 * time.Millisecond, Tick: 50 * time.Millisecond}
	_, s, err := w.r.rt.Session(context.Background(), w.m.id.DeviceID, opt)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the session outlived the silence limit of its dial")
	}
}

func TestTheMailClientDialsItsAnchorsWithQuickTimers(t *testing.T) {
	w := newMailboxWorld(t)
	tm := node.ClientDialOpt(w.r.rt, [32]byte(w.m.id.DeviceID)).Timers
	if tm.KeepaliveMin != 15*time.Second || tm.KeepaliveMax != 15*time.Second || tm.PongMin != 3*time.Second {
		t.Fatalf("%+v", tm)
	}
}

func TestAServerMailboxHasTheLimitsOfAnAnchorAndKnowsTheListed(t *testing.T) {
	server := newTestNodeWith(t, cards.Visible, true, []carrier.Listener{newCarrierQueue()}, nil, func(c *node.Config) {
		c.Profile = node.Profile{Platform: node.PlatformServer, Roles: []node.Role{node.RoleMailbox}}
	})
	server.start(t)
	if got := node.MailboxLimits(server.rt); got != mailbox.AnchorLimits() {
		t.Fatalf("%+v", got)
	}
	w := newMailboxWorld(t)
	if got := node.MailboxLimits(w.m.rt); got != mailbox.DefaultLimits() {
		t.Fatalf("a desktop relay: %+v", got)
	}
	a, b := anchorID(1), anchorID(2)
	if node.ListedAnchor(server.rt, a) {
		t.Fatal("listed before any list")
	}
	if err := listNodes(server.rt, 1, a); err != nil {
		t.Fatal(err)
	}
	if !node.ListedAnchor(server.rt, a) || node.ListedAnchor(server.rt, b) {
		t.Fatal("the list is not what was set")
	}
	if err := listNodes(server.rt, 2, b); err != nil {
		t.Fatal(err)
	}
	if node.ListedAnchor(server.rt, a) || !node.ListedAnchor(server.rt, b) {
		t.Fatal("a new list does not replace the old one")
	}
}

func listNodes(rt *node.Runtime, seq uint64, n [32]byte) error {
	_, err := rt.ApplyAnchorList(seq, []node.SignedAnchor{{Node: n}})
	return err
}
