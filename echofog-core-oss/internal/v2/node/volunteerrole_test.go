package node_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// A voluntary anchor is reached without masking: it is only ever the second of the two.
func TestAVolunteerNeverTakesTheFirstPlace(t *testing.T) {
	for account := byte(1); account < 20; account++ {
		unmasked := []node.AnchorCandidate{volunteer(1, "x", "a", "a1"), volunteer(2, "y", "b", "b1")}
		unmasked[0].Unmasked, unmasked[1].Unmasked = true, true
		w := &anchorWorld{now: newAnchorWorld(0, each).now, vols: unmasked}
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

// With the strict mode the node does not even watch the unmasked anchors.
func TestNoUnmaskedAnchorsInTheStrictMode(t *testing.T) {
	for _, strict := range []bool{false, true} {
		n := newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) {
			c.Chat = true
			c.MailboxRelays = func() [][32]byte { return nil }
			c.NoUnmaskedAnchors = strict
		})
		n.start(t)
		if got := node.WatchesVolunteers(n.rt); got == strict {
			t.Errorf("strict %v: watches %v", strict, got)
		}
	}
}

func TestTheMailServerOfAVolunteer(t *testing.T) {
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
