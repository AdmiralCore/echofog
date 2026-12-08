package node_test

import (
	"bytes"
	"context"
	"crypto/mlkem"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatcrypto "github.com/echofog/echofog-core/internal/v2/chat/crypto"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// The forwarder is of another operator than the mailbox relay where that is known, else of another
// network, else any.
func TestForwardersOfAnotherOperatorThenNetworkComeFirst(t *testing.T) {
	net := func(s string) netip.Prefix { return netip.MustParsePrefix(s) }
	m := node.ForwarderForTest{Device: 'm', Operator: "one", Network: net("198.51.0.0/16")}
	got := node.OrderForwardersForTest(m,
		node.ForwarderForTest{Device: 'a', Operator: "one", Network: net("203.0.0.0/16")},
		node.ForwarderForTest{Device: 'b', Network: net("198.51.0.0/16")},
		node.ForwarderForTest{Device: 'c', Network: net("203.0.0.0/16")},
		node.ForwarderForTest{Device: 'd', Operator: "two", Network: net("198.51.0.0/16")},
		node.ForwarderForTest{Device: 'e', Operator: "two", Network: net("203.0.0.0/16")},
	)
	if string(got) != "edcba" {
		t.Fatalf("order %q, want edcba", got)
	}
}

// mailServer is a started mail server whose public card names host.
func mailServer(t *testing.T, q *carrierQueue, host string) *testNode {
	t.Helper()
	n := newTestNodeFull(t, cards.Visible, true, []carrier.Listener{q}, nil, func(c *cards.Config) {
		c.Role, c.Flags = objects.RoleServer, objects.FlagMailbox
		c.Listeners[0].Host = host
	}, func(c *node.Config) {
		c.Profile = node.Profile{Platform: node.PlatformDesktop, Roles: []node.Role{node.RoleMailbox}}
	})
	n.start(t)
	return n
}

// forwarderWorld is a mailbox world with one more mail relay g, whose card a hidden sender holds.
func forwarderWorld(t *testing.T) (w *mailboxWorld, g, sender *testNode, connected func() [][32]byte) {
	t.Helper()
	w = newMailboxWorld(t)
	qG := newCarrierQueue()
	g = mailServer(t, qG, "192.0.2.7")

	connected = func() (out [][32]byte) {
		for _, c := range sender.rt.RelayCandidates() {
			if c.Connected && c.Flags&objects.FlagMailbox != 0 {
				out = append(out, [32]byte(c.Device))
			}
		}
		return out
	}
	sender = newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) {
		c.Chat = true
		c.MailboxRelays = func() [][32]byte { return nil }
		c.MailboxVia = func() [][32]byte { return append(connected(), [32]byte(w.m.id.DeviceID)) }
	})
	sender.start(t)
	base := w.dialOpts(t)
	node.SetMailboxClientOpts(sender.rt, func(device [32]byte) node.DialOpt {
		if device != [32]byte(g.id.DeviceID) {
			return base(device)
		}
		pair := memcarrier.NewQUIC()
		qG.push(pair.Server)
		return node.DialOpt{Card: g.publicCard(t), Carrier: pair.Client}
	})
	if err := sender.rt.IngestPeerCard(g.publicCard(t).Env.Raw); err != nil {
		t.Fatal(err)
	}
	return w, g, sender, connected
}

// A node that had to hand a letter to the mailbox relay itself counts it and connects a second relay,
// so that the next letter takes two hops.
func TestAfterASingleHopTheNodeConnectsASecondRelay(t *testing.T) {
	w, g, sender, connected := forwarderWorld(t)

	var got [][]byte
	var mu sync.Mutex
	box := newClientReceiver(t, w, &got, &mu)
	if err := box.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	q := box.Queues()[0]
	card := w.m.publicCard(t)
	target := chat.MailTarget{Relay: [32]byte(w.m.id.DeviceID), Queue: q.Queue, NotAfter: q.Expires, RelayCard: card.Env.Raw}
	send := func() {
		env, err := chatcrypto.SealEnvelope([32]byte(w.r.id.NodeID), [32]byte{9}, aSealKEM(t), bytes.Repeat([]byte{1}, 100))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := node.MailOutForTest(sender.rt).DepositTo(ctx, target, env); err != nil && err != mailbox.ErrRefused {
			t.Fatal(err)
		}
	}
	send()
	if n := sender.rt.SingleHopMail(); n != 1 {
		t.Fatalf("%d single hops counted, want 1", n)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		found := false
		for _, id := range connected() {
			found = found || id == [32]byte(g.id.DeviceID)
		}
		if found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no second relay was connected")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The node keeps two mail relays connected without waiting for a letter that had to take one hop.
func TestTheNodeKeepsMailRelaysConnectedWithNoLetterSent(t *testing.T) {
	w, g, sender, connected := forwarderWorld(t)
	node.EnsureForwardersForTest(sender.rt)
	if got := connected(); len(got) != 1 || got[0] != [32]byte(g.id.DeviceID) {
		t.Fatalf("connected mail relays: %d", len(got))
	}
	// the card of a second one is learnt: it is connected on the next round
	q := newCarrierQueue()
	h := mailServer(t, q, "198.18.0.9")
	base := w.dialOpts(t)
	node.SetMailboxClientOpts(sender.rt, func(device [32]byte) node.DialOpt {
		if device != [32]byte(h.id.DeviceID) {
			return base(device)
		}
		pair := memcarrier.NewQUIC()
		q.push(pair.Server)
		return node.DialOpt{Card: h.publicCard(t), Carrier: pair.Client}
	})
	if err := sender.rt.IngestPeerCard(h.publicCard(t).Env.Raw); err != nil {
		t.Fatal(err)
	}
	node.EnsureForwardersForTest(sender.rt)
	if got := connected(); len(got) != 2 {
		t.Fatalf("connected mail relays after the second card: %d", len(got))
	}
}

// aSealKEM is a sealing key nobody holds the other half of.
func aSealKEM(t *testing.T) []byte {
	t.Helper()
	dk, err := mlkem.GenerateKey768()
	if err != nil {
		t.Fatal(err)
	}
	return dk.EncapsulationKey().Bytes()
}
