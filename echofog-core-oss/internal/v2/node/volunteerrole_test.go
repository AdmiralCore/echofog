package node_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// A volunteer found by the node itself is only ever the second of the two.
func TestAVolunteerNeverTakesTheFirstPlace(t *testing.T) {
	t.Parallel()
	for account := byte(1); account < 20; account++ {
		found := []node.AnchorCandidate{volunteer(1, "x", "a", "a1"), volunteer(2, "y", "b", "b1")}
		found[0].SecondOnly, found[1].SecondOnly = true, true
		w := &anchorWorld{now: newAnchorWorld(0, each).now, vols: found}
		c := w.chooser(account)
		if got := c.Choose(); len(got) != 0 {
			t.Fatalf("none of ours yet: %x", got)
		}
		w.pool = []node.AnchorCandidate{{ID: anchorID(100), Provider: "as1"}}
		if got := c.Choose(); len(got) != 2 || got[0] != anchorID(100) {
			t.Fatalf("account %d: %x", account, got)
		}
	}
}

// With the strict mode the node does not even watch the found anchors.
func TestNoVolunteerAnchorsInTheStrictMode(t *testing.T) {
	t.Parallel()
	for _, strict := range []bool{false, true} {
		n := newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) {
			c.Chat = true
			c.MailboxRelays = func() [][32]byte { return nil }
			c.NoVolunteerAnchors = strict
		})
		n.start(t)
		if got := node.WatchesVolunteers(n.rt); got == strict {
			t.Errorf("strict %v: watches %v", strict, got)
		}
	}
}

func userServerNode(t *testing.T, host string, role, flags uint32) *testNode {
	t.Helper()
	n := newTestNodeFull(t, cards.Visible, true, nil, nil, func(c *cards.Config) {
		c.Role, c.Flags = role, flags
		c.Listeners[1].Host = host // the reality2-quic address: the only one of a public card
	}, nil)
	n.start(t)
	return n
}

const volunteerFlags = objects.FlagMailbox | objects.FlagRelay

// A volunteer is a user's node whose public card offers mail at a camouflaged address.
func TestTheCardOfAVolunteer(t *testing.T) {
	t.Parallel()
	v := userServerNode(t, "198.51.100.7", objects.RoleUser, volunteerFlags)
	got, ok := node.VolunteerCandidateOf(v.publicCard(t))
	want := node.AnchorCandidate{ID: [32]byte(v.id.DeviceID), Volunteer: true, SecondOnly: true,
		Owner: got.Owner, Provider: "198.51.0.0/16", Net24: "198.51.100.0/24"}
	if !ok || got != want || got.Owner == "" {
		t.Fatalf("%v %+v", ok, got)
	}
	for name, n := range map[string]*testNode{
		"a server":          userServerNode(t, "198.51.100.8", objects.RoleServer, volunteerFlags),
		"no mail":           userServerNode(t, "198.51.100.9", objects.RoleUser, objects.FlagRelay),
		"a private address": userServerNode(t, "192.168.1.9", objects.RoleUser, volunteerFlags),
	} {
		if _, ok := node.VolunteerCandidateOf(n.publicCard(t)); ok {
			t.Errorf("%s: taken for a volunteer", name)
		}
	}
}

// A node finds the volunteers among the cards it holds, and one it is connected to is not one of
// ours for being a configured relay.
func TestVolunteersAreFoundAmongTheCards(t *testing.T) {
	t.Parallel()
	v := userServerNode(t, "198.51.100.7", objects.RoleUser, volunteerFlags)
	n := newTestNode(t, cards.Hidden, false, nil, nil)
	n.start(t)
	if err := n.rt.IngestPeerCard(v.publicCard(t).Env.Raw); err != nil {
		t.Fatal(err)
	}
	if got := ids(node.VolunteersFound(n.rt)); !slices.Equal(got, [][32]byte{[32]byte(v.id.DeviceID)}) {
		t.Fatalf("found %x", got)
	}
	plain := anchorID(7)
	if got := ids(node.AnchorPoolOf(n.rt, [32]byte(v.id.DeviceID), plain)); !slices.Equal(got, [][32]byte{plain}) {
		t.Fatalf("ours: %x", got)
	}
}

func TestTheMailServerOfAVolunteer(t *testing.T) {
	t.Parallel()
	for _, draining := range []bool{false, true} {
		n := newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) {
			c.Volunteer = &node.VolunteerRole{Disk: 100 << 20, TrafficPerDay: 7 << 20, Draining: draining}
		})
		n.start(t)
		signer, err := keys.NewEd25519Signer(bytes.Repeat([]byte{0x42}, 32))
		if err != nil {
			t.Fatal(err)
		}
		srv := node.MailServer(n.rt)
		if srv == nil {
			t.Fatal("no mail server")
		}
		if l := srv.Limits(); l.TotalBytes != 50<<20 || l.TrafficBytesPerDay != 7<<20 {
			t.Fatalf("%+v", l)
		}
		_, err = srv.CreateQueue(mailbox.Peer{SID: [16]byte{1}}, mailbox.QueueCreate{Req: 1,
			Queue: bytes.Repeat([]byte{9}, mailbox.QueueSize), AuthKey: signer.Public().Key(), TTL: 1})
		if draining != errors.Is(err, mailbox.ErrRefused) {
			t.Errorf("draining %v: %v", draining, err)
		}
	}
}

// A node that listens nowhere and knows no public address of its own passes only the word of its
// owner.
func TestTheSelfCheckOfANodeWithoutAnAddress(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, cards.Hidden, false, nil, nil)
	n.start(t)
	res := n.rt.VolunteerSelfCheck(context.Background(), true)
	want := []string{node.CheckPublicIP, node.CheckPort, node.CheckOutside}
	if res.Offer || !slices.Equal(res.Failed, want) {
		t.Fatalf("%+v", res)
	}
}
