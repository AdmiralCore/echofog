package node

import (
	"bytes"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/objects"
)

// ANCHOR-CARD-ASK: what a neighbour is answered with, and what is taken from its answer.

func TestACardAskedOfNeighboursIsGivenSignedAndVerifiedWhenTaken(t *testing.T) {
	t.Parallel()
	r, book, card := dialedCard(t, objects.RoleServer, objects.FlagMailbox, objects.ScopePublic)
	hs := card.HsKey.Key()
	if got := r.AnchorCardOf(card.NodeID, hs); got != nil {
		t.Fatal("a card nobody put in the book")
	}
	forged := bytes.Clone(card.Env.Raw)
	forged[len(forged)-1] ^= 0xff
	if r.TakeAnchorCard(forged, card.NodeID, hs) || book.Latest(card.DeviceID) != nil {
		t.Fatal("a card with a broken signature was taken")
	}
	other := bytes.Clone(hs)
	other[0] ^= 0xff
	if r.TakeAnchorCard(card.Env.Raw, card.NodeID, other) || book.Latest(card.DeviceID) != nil {
		t.Fatal("a card of another key was taken")
	}
	if !r.TakeAnchorCard(card.Env.Raw, card.NodeID, hs) {
		t.Fatal("the signed card was refused")
	}
	if got := r.AnchorCardOf(card.NodeID, hs); !bytes.Equal(got, card.Env.Raw) {
		t.Fatalf("the card is not given back as signed: %d bytes", len(got))
	}
	if r.AnchorCardOf(card.NodeID, other) != nil {
		t.Fatal("a card given for another key")
	}
}

// only the public card of a server that keeps mail travels between neighbours
func TestACardThatIsNotAnAnchorsIsNotGiven(t *testing.T) {
	t.Parallel()
	r, book, card := dialedCard(t, objects.RoleServer, 0, objects.ScopePublic)
	if _, err := book.Add(card); err != nil {
		t.Fatal(err)
	}
	if r.AnchorCardOf(card.NodeID, card.HsKey.Key()) != nil || r.TakeAnchorCard(card.Env.Raw, card.NodeID, card.HsKey.Key()) {
		t.Fatal("a card of a node that keeps no mail travels")
	}
}
