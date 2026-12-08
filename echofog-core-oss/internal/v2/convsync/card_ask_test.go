package convsync

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// ANCHOR-CARD-ASK (1033b): a member who cannot reach the anchor of another for want of its card asks the neighbours.

func askWorld(t *testing.T, n int) (*mailWorld, []byte, []byte) {
	w := newMailWorld(t, n)
	w.needCard = true
	w.cardKnown = map[[32]byte]bool{}
	w.sessions = map[[2]int]bool{}
	node, hs := bytes.Repeat([]byte{7}, 32), bytes.Repeat([]byte{17}, 32)
	return w, node, hs
}

func (w *mailWorld) link(a, b int) { w.sessions[[2]int{a, b}], w.sessions[[2]int{b, a}] = true, true }

func (w *mailWorld) hold(i int, node, card []byte) {
	if w.held == nil {
		w.held = map[int]map[[32]byte][]byte{}
	}
	if w.held[i] == nil {
		w.held[i] = map[[32]byte][]byte{}
	}
	w.held[i][[32]byte(node)] = card
}

func askBytes(t *testing.T, c convlog.Conv, node, hs []byte) []byte {
	t.Helper()
	b, err := convlog.EncodeSync(&convlog.Sync{M: &convlog.Sync_CardAsk{CardAsk: &convlog.CardAsk{Conv: c.ID[:], Node: node, Hs: hs}}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// B has no card in its record and A holds none; C, with a session to A, holds it: the letter to B goes
func TestACardIsAskedOfANeighbourAndTheLetterGoes(t *testing.T) {
	w, node, hs := askWorld(t, 3)
	w.link(0, 2)
	w.setReach(1, node, hs, nil)
	w.hold(2, node, []byte("X!"))
	w.publish(0, convlog.Draft{Kind: 200, Body: []byte{1}})
	w.deliver()
	if !w.same(0, 1) || w.ms[0].eng.WaitingLetters() != 0 {
		t.Fatalf("B did not get it; waiting %d, asks %d, answers %d", w.ms[0].eng.WaitingLetters(), w.asks, w.answers)
	}
	if w.asks == 0 || w.answers != 1 {
		t.Fatalf("asks %d, answers %d", w.asks, w.answers)
	}
}

// nobody answers when the neighbour does not hold the card: the letter waits, silence is not an error
func TestNoAnswerLeavesTheLetterWaiting(t *testing.T) {
	w, node, hs := askWorld(t, 3)
	w.link(0, 2)
	w.setReach(1, node, hs, nil)
	w.publish(0, convlog.Draft{Kind: 200, Body: []byte{1}})
	w.deliver()
	if w.answers != 0 || w.ms[0].eng.WaitingLetters() != 1 {
		t.Fatalf("answers %d, waiting %d", w.answers, w.ms[0].eng.WaitingLetters())
	}
}

// the card of an anchor no member of the space names is not given: a neighbour does not leak the card of an outsider
func TestACardOfAnAnchorOfNoMemberIsNotGiven(t *testing.T) {
	w, node, hs := askWorld(t, 3)
	w.link(0, 2)
	w.hold(2, node, []byte("X!")) // C holds it, but no record of the space names the anchor
	w.ms[2].eng.onSync(context.Background(), NodeOf(w.ms[0].pub), askBytes(t, w.group, node, hs))
	if w.answers != 0 {
		t.Fatalf("answered about an anchor of nobody: %d", w.answers)
	}
	// and the right key matters: the anchor is named with another handshake key
	w.setReach(1, node, bytes.Repeat([]byte{18}, 32), nil)
	w.ms[2].eng.onSync(context.Background(), NodeOf(w.ms[0].pub), askBytes(t, w.group, node, hs))
	if w.answers != 0 {
		t.Fatalf("answered for a key no record names: %d", w.answers)
	}
}

// a question about a space the answerer is not in, or from one who is not in the space, is met with silence
func TestAnOutsiderIsNotAnswered(t *testing.T) {
	w, node, hs := askWorld(t, 3)
	w.setReach(1, node, hs, nil)
	w.hold(2, node, []byte("X!"))
	w.outsider = bytes.Repeat([]byte{5}, 32)
	w.ms[2].eng.onSync(context.Background(), NodeOf([32]byte(w.outsider)), askBytes(t, w.group, node, hs))
	if w.answers != 0 {
		t.Fatalf("answered a stranger: %d", w.answers)
	}
	other := convlog.Group("other")
	w.ms[2].eng.onSync(context.Background(), NodeOf(w.ms[0].pub), askBytes(t, other, node, hs))
	if w.answers != 0 {
		t.Fatalf("answered about a space it is not in: %d", w.answers)
	}
}

// a card that does not verify is dropped and the letter keeps waiting; an answer nobody asked for is not even looked at
func TestAForgedCardIsRejected(t *testing.T) {
	w, node, hs := askWorld(t, 3)
	w.link(0, 2)
	w.setReach(1, node, hs, nil)
	w.hold(2, node, []byte("forged"))
	w.publish(0, convlog.Draft{Kind: 200, Body: []byte{1}})
	w.deliver()
	if w.same(0, 1) || w.ms[0].eng.WaitingLetters() != 1 || w.takes == 0 {
		t.Fatalf("the forged card was taken: same %v waiting %d takes %d", w.same(0, 1), w.ms[0].eng.WaitingLetters(), w.takes)
	}
	// an answer with a good card, but nobody asked this node about it now
	w2, node2, hs2 := askWorld(t, 3)
	b, _ := convlog.EncodeSync(&convlog.Sync{M: &convlog.Sync_CardAnswer{CardAnswer: &convlog.CardAnswer{Conv: w2.group.ID[:], Node: node2, Hs: hs2, Card: []byte("X!")}}})
	w2.setReach(1, node2, hs2, nil)
	w2.ms[0].eng.onSync(context.Background(), NodeOf(w2.ms[2].pub), b)
	if w2.takes != 0 || len(w2.cardKnown) != 0 {
		t.Fatalf("an answer nobody asked for was taken: %d", w2.takes)
	}
}

// an answer bigger than a card is not looked at
func TestAnOversizedAnswerIsDropped(t *testing.T) {
	w, node, hs := askWorld(t, 3)
	w.link(0, 2)
	w.setReach(1, node, hs, nil)
	w.hold(2, node, bytes.Repeat([]byte{1}, convlog.MaxAnchorCard+1))
	w.publish(0, convlog.Draft{Kind: 200, Body: []byte{1}})
	w.deliver()
	if w.takes != 0 {
		t.Fatalf("an oversized card was passed on to verify: %d", w.takes)
	}
}

// at most 3 neighbours are asked at a time, only those with a session, and the same target is not asked again within a minute
func TestAskingIsBounded(t *testing.T) {
	w, node, hs := askWorld(t, 7)
	for j := 2; j < 7; j++ {
		w.link(0, j)
	}
	w.setReach(1, node, hs, nil)
	w.publish(0, convlog.Draft{Kind: 200, Body: []byte{1}})
	w.deliver()
	if w.asks != 3 {
		t.Fatalf("asked %d neighbours", w.asks)
	}
	w.pass(30 * time.Second) // the letter is tried again, the target is the same
	w.deliver()
	if w.asks != 3 {
		t.Fatalf("asked again within a minute: %d", w.asks)
	}
	w.pass(2 * time.Minute)
	w.deliver()
	if w.asks != 5 { // the two of the five not asked yet
		t.Fatalf("not asked again after a minute: %d", w.asks)
	}
}

// one peer may put only a few questions in a minute
func TestQuestionsFromOnePeerAreLimited(t *testing.T) {
	w, node, hs := askWorld(t, 3)
	w.setReach(1, node, hs, nil)
	w.hold(2, node, []byte("X!"))
	raw := askBytes(t, w.group, node, hs)
	for i := 0; i < 25; i++ {
		w.ms[2].eng.onSync(context.Background(), NodeOf(w.ms[0].pub), raw)
	}
	if w.answers != 10 {
		t.Fatalf("answered %d of 25 questions", w.answers)
	}
	w.pass(time.Minute)
	w.ms[2].eng.onSync(context.Background(), NodeOf(w.ms[0].pub), raw)
	if w.answers != 11 {
		t.Fatalf("the limit did not refill: %d", w.answers)
	}
}

// six neighbours and nobody holds the card: the first two questions go to six different ones, three and three
func TestTheQuestionsGoRoundAllTheNeighbours(t *testing.T) {
	w, node, hs := askWorld(t, 8)
	for j := 2; j < 8; j++ {
		w.link(0, j)
	}
	w.setReach(1, node, hs, nil)
	w.publish(0, convlog.Draft{Kind: 200, Body: []byte{1}})
	w.deliver()
	for i := 0; i < 20 && len(w.askedTo) < 12; i++ {
		w.pass(time.Minute)
		w.deliver()
	}
	if len(w.askedTo) < 12 {
		t.Fatalf("questions: %d", len(w.askedTo))
	}
	for from := 0; from < 12; from += 6 { // each turn round the neighbours asks every one of them once
		seen := map[[32]byte]bool{}
		for _, p := range w.askedTo[from : from+6] {
			seen[p] = true
		}
		if len(seen) != 6 {
			t.Fatalf("questions %d..%d went to %d different neighbours", from, from+5, len(seen))
		}
	}
}

// the card is at the 6th neighbour of six (and at any other place): it is found by the second question
func TestACardAtTheSixthNeighbourIsFound(t *testing.T) {
	for holder := 2; holder < 8; holder++ {
		w, node, hs := askWorld(t, 8)
		for j := 2; j < 8; j++ {
			w.link(0, j)
		}
		w.setReach(1, node, hs, nil)
		w.hold(holder, node, []byte("X!"))
		w.publish(0, convlog.Draft{Kind: 200, Body: []byte{1}})
		w.deliver()
		w.pass(2 * time.Minute)
		w.deliver()
		if w.ms[0].eng.WaitingLetters() != 0 || w.answers != 1 || w.asks > 6 {
			t.Fatalf("holder %d: asks %d, answers %d, waiting %d", holder, w.asks, w.answers, w.ms[0].eng.WaitingLetters())
		}
	}
}
