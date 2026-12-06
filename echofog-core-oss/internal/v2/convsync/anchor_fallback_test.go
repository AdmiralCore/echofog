package convsync

import (
	"bytes"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// ANCHOR-CARD-FALLBACK-1: a member whose record carries no card of its anchor is still reached.

// setReach publishes member i's way in: its queue on the anchor (node, hs), with the card of the anchor when given.
func (w *mailWorld) setReach(i int, node, hs, card []byte) {
	w.t.Helper()
	m := w.ms[i]
	seal, _ := m.inbox.Keys.Public()
	var q [16]byte
	q[0] = byte(i + 1)
	w.queue[q] = i
	reach, _, err := m.eng.Log().AppendReach(w.group, convlog.EncodeReachBodyExt([]byte("card"), make([]byte, convlog.ReachSecretLen),
		make([]byte, 32), uint64(w.now.Add(24*time.Hour).Unix()), convlog.ReachExt{
			Anchors: []*convlog.ReachAnchor{{Node: node, Hs: hs, Card: card}},
			Queue:   &convlog.ReachQueue{Anchor: node, Queue: q[:], NotAfter: uint64(w.now.Add(30 * 24 * time.Hour).Unix())},
			SealKey: seal,
		}))
	if err != nil {
		w.t.Fatal(err)
	}
	for _, o := range w.ms {
		if o != m {
			if _, _, err := o.eng.Log().Ingest(w.group, reach); err != nil {
				w.t.Fatal(err)
			}
		}
	}
}

// the card of the anchor is asked of the neighbours: the records of the other members of the space that name the same
// anchor (node and key) and carry its card
func TestTheCardOfAnAnchorIsTakenFromTheRecordOfAnotherMember(t *testing.T) {
	w := newMailWorld(t, 3)
	w.needCard = true
	node, hs := bytes.Repeat([]byte{7}, 32), bytes.Repeat([]byte{17}, 32)
	w.setReach(1, node, hs, nil)          // B: the record has no card
	w.setReach(2, node, hs, []byte("X!")) // C: same anchor, with the card
	got := w.ms[0].eng.addresses(w.group)[w.ms[1].pub].Queues
	if len(got) != 1 || string(got[0].Offered) != "X!" {
		t.Fatalf("queues of B: %+v", got)
	}
	// another anchor with another key is not that card
	w.setReach(2, node, bytes.Repeat([]byte{18}, 32), []byte("other key"))
	if got := w.ms[0].eng.addresses(w.group)[w.ms[1].pub].Queues; len(got) != 1 || len(got[0].Offered) != 0 {
		t.Fatalf("a card of an anchor with another key was taken: %+v", got)
	}
}

// B has no card in its record, a neighbour has: the letter is delivered
func TestALetterGoesToAMemberWhoseCardIsAtANeighbour(t *testing.T) {
	w := newMailWorld(t, 3)
	w.needCard = true
	node, hs := bytes.Repeat([]byte{7}, 32), bytes.Repeat([]byte{17}, 32)
	w.setReach(1, node, hs, nil)
	w.setReach(2, node, hs, []byte("X!"))
	w.publish(0, convlog.Draft{Kind: 200, Body: []byte{1}})
	w.deliver()
	if !w.same(0, 1) || w.ms[0].eng.WaitingLetters() != 0 {
		t.Fatalf("B did not get it; waiting %d", w.ms[0].eng.WaitingLetters())
	}
}

// nobody knows the card: the letter waits in the queue of the sender (not an error, not lost), and goes once the card is there
func TestALetterWaitsForTheCardAndGoesWhenItAppears(t *testing.T) {
	w := newMailWorld(t, 2)
	w.needCard = true
	w.cardKnown = map[[32]byte]bool{}
	node, hs := bytes.Repeat([]byte{7}, 32), bytes.Repeat([]byte{17}, 32)
	w.setReach(1, node, hs, nil)
	w.publish(0, convlog.Draft{Kind: 200, Body: []byte{1}})
	w.deliver()
	if w.same(0, 1) || w.ms[0].eng.WaitingLetters() != 1 {
		t.Fatalf("the letter should wait: same %v, waiting %d", w.same(0, 1), w.ms[0].eng.WaitingLetters())
	}
	w.pass(time.Minute) // tries again, still nobody knows
	if w.same(0, 1) || w.ms[0].eng.WaitingLetters() != 1 {
		t.Fatalf("it is still waiting: waiting %d", w.ms[0].eng.WaitingLetters())
	}
	w.cardKnown[[32]byte(node)] = true // the card came (the DHT, a neighbour, a session)
	w.pass(10 * time.Minute)
	if !w.same(0, 1) || w.ms[0].eng.WaitingLetters() != 0 {
		t.Fatalf("it did not go: same %v, waiting %d", w.same(0, 1), w.ms[0].eng.WaitingLetters())
	}
}

// the waiting is bounded: after its life a letter is let go (the next comparison brings the event), and the queue never grows past its limit
func TestAWaitingLetterIsLetGoAfterItsLifeAndTheQueueIsBounded(t *testing.T) {
	w := newMailWorld(t, 2)
	w.needCard = true
	w.cardKnown = map[[32]byte]bool{}
	w.setReach(1, bytes.Repeat([]byte{7}, 32), bytes.Repeat([]byte{17}, 32), nil)
	for i := 0; i < 3; i++ {
		w.publish(0, convlog.Draft{Kind: 200, Body: []byte{byte(i)}})
	}
	if n := w.ms[0].eng.WaitingLetters(); n == 0 || n > 3 {
		t.Fatalf("waiting %d, want 1..3", n)
	}
	w.pass(3 * time.Hour)
	if n := w.ms[0].eng.WaitingLetters(); n != 0 {
		t.Fatalf("%d letters wait after their life", n)
	}
}
