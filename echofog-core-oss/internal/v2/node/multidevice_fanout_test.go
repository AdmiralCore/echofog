package node_test

import (
	"context"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// A recipient of two devices behind anchors in memory: the sender knows the queue of the first and the
// keys of the second. The first gets the letter; the second gets it once it has announced its queue.
func TestASecondDeviceGetsTheLetterOnceItAnnouncesItsQueue(t *testing.T) {
	w := newEntryWorld(t)
	s1, err := identity.NewThrowawaySeeds()
	if err != nil {
		t.Fatal(err)
	}
	s2, err := identity.NewThrowawaySeeds()
	if err != nil {
		t.Fatal(err)
	}
	s2.Account = s1.Account

	var senderID, recipient [32]byte
	announce := false
	a := entryClientWith(t, w, func(c *node.Config) {
		c.ChatContacts = func() [][32]byte { return [][32]byte{recipient} }
	})
	senderID = [32]byte(a.id.NodeID)

	oldIdentity, oldSeq := newIdentity, listSeq
	defer func() { newIdentity, listSeq = oldIdentity, oldSeq }()
	device := func(s identity.ThrowawaySeeds, contacts func() [][32]byte) *mailNode {
		newIdentity = func() (*identity.Throwaway, error) { return identity.ThrowawayFromSeeds(s) }
		listSeq = 1
		return entryClientWith(t, w, func(c *node.Config) {
			c.ChatContacts = contacts
			if s.Device != s1.Device { // restored from the phrase: it signs no list, the first device links it
				_ = c.Store.Store(node.PublishNamespace).Put([]byte(node.RestoredKey), []byte{1})
			}
		})
	}
	b1 := device(s1, nil)
	b2 := device(s2, func() [][32]byte {
		if !announce {
			return nil
		}
		return [][32]byte{senderID}
	})
	newIdentity, listSeq = oldIdentity, oldSeq
	recipient = [32]byte(b1.id.NodeID)
	if b1.id.NodeID != b2.id.NodeID || b1.id.DeviceID == b2.id.DeviceID {
		t.Fatal("the test needs two devices of one account")
	}
	// both devices list both: only the first one signs
	linked, err := b1.rt.AddLinkedDevice(b2.device.Public())
	if err != nil {
		t.Fatal(err)
	}
	if err := b2.rt.AddOwnDeviceListForTest(linked); err != nil {
		t.Fatal(err)
	}
	for _, n := range []*mailNode{a, b1, b2} {
		knows(t, n, w)
	}
	aIntro := a.intro(t)
	for _, n := range []*mailNode{b1, b2} {
		if err := node.OfferIntro(n.rt, senderID, aIntro); err != nil {
			t.Fatal(err)
		}
	}
	if err := node.OfferIntro(a.rt, recipient, b1.intro(t)); err != nil {
		t.Fatal(err)
	}
	if err := node.OfferKeys(a.rt, recipient, b2.intro(t)); err != nil {
		t.Fatal(err)
	}

	if _, err := a.rt.Chat().Send(context.Background(), recipient, &chatpb.PersonalMessageProto{Text: "to both of you"}); err != nil {
		t.Fatal(err)
	}
	b1.fetch(t, "the letter on the first device", func() bool { a.rt.RetryChat(nil); return b1.got("to both of you") })
	// the second has announced nothing: the sender holds its copy
	until := time.Now().Add(3 * time.Second)
	for time.Now().Before(until) {
		a.rt.RetryChat(nil)
		time.Sleep(200 * time.Millisecond)
	}
	if b2.got("to both of you") {
		t.Fatal("the second device got the letter before it announced a queue")
	}
	announce = true
	b2.rt.AnnounceQueuesForTest()
	// no RetryChat here: the announcement itself has to wake the copy
	b2.fetch(t, "the letter on the second device", func() bool { b2.rt.RetryChat(nil); return b2.got("to both of you") })
}
