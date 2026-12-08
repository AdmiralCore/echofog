package convlog

import (
	"bytes"
	"testing"
)

// A record carries the card of each anchor, up to MaxAnchorCard bytes each; without cards its bound
// stays as it was, and a record of before reads as it did.
func TestAReachRecordCarriesTheCardsOfItsAnchors(t *testing.T) {
	g := newReachGroup(t)
	with := func(first, second int) ReachExt {
		e := goodExt()
		e.Anchors[0].Card, e.Anchors[1].Card = bytes.Repeat([]byte{21}, first), bytes.Repeat([]byte{22}, second)
		return e
	}
	raw, _, err := g.subLog.AppendReach(g.c, extBody(700, with(MaxAnchorCard, MaxAnchorCard)))
	if err != nil {
		t.Fatalf("a record with two cards: %v", err)
	}
	ingest(t, g.ownerLog, g.c, raw)
	r := g.ownerLog.Reaches(g.c)[ownerKey(g.sub)]
	if len(r.Anchors) != 2 || len(r.Anchors[0].Card) != MaxAnchorCard || r.Anchors[1].Card[0] != 22 {
		t.Fatalf("the cards of the record: %+v", r.Anchors)
	}
	if _, err := checkReachBody(extBody(300, with(MaxAnchorCard+1, 0))); err == nil {
		t.Fatal("a card over the bound")
	}
	// the cards do not make room for anything else
	if _, err := checkReachBody(extBody(MaxReachCard, with(400, 400))); err == nil {
		t.Fatalf("a record above %d bytes without its cards", MaxReachBody)
	}
}
