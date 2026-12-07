package node_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/node"
)

// The full link behind a short one lies on an anchor of its owner: somebody on another anchor
// fetches it by the token, and after the revocation there is nothing to fetch.
func TestTheCardOfAShortLinkIsFetchedFromTheAnchorUntilItIsDropped(t *testing.T) {
	w := newMailboxWorld(t)
	a, b := chatOn(t, w, w.m, w.qF), chatOn(t, w, w.f, w.qM)
	a.intro(t)
	b.intro(t)
	if err := b.rt.IngestPeerCard(w.m.publicCard(t).Env.Raw); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	sumOf := func(blob []byte) [8]byte { s := sha256.Sum256(blob); return [8]byte(s[:8]) }
	first, second := []byte("the full link"), []byte("the full link, a day later")
	if _, _, err := a.rt.PutLinkCard(ctx, "contact", first); err == nil {
		t.Fatal("a card went to an anchor a reader could not find")
	}
	relay := w.m.publicCard(t)
	if _, err := a.rt.ApplyAnchorList(1, []node.SignedAnchor{{Node: relay.NodeID, HS: [32]byte(relay.HsKey.Key())}}); err != nil {
		t.Fatal(err)
	}
	// the reader holds the same signed list
	if _, err := b.rt.ApplyAnchorList(1, []node.SignedAnchor{{Node: relay.NodeID, HS: [32]byte(relay.HsKey.Key())}}); err != nil {
		t.Fatal(err)
	}
	anchor, token, err := a.rt.PutLinkCard(ctx, "contact", first)
	if err != nil {
		t.Fatal(err)
	}
	if anchor != [32]byte(w.m.id.NodeID) {
		t.Fatal("the card is not on the anchor of its owner")
	}
	again, same, err := a.rt.PutLinkCard(ctx, "contact", second)
	if err != nil || again != anchor || same != token {
		t.Fatalf("a newer card of the same link keeps its pointer: %v", err)
	}
	for _, blob := range [][]byte{first, second} {
		got, err := b.rt.GetLinkCard(ctx, anchor, token, sumOf(blob))
		if err != nil || string(got) != string(blob) {
			t.Fatalf("fetch %q: %q %v", blob, got, err)
		}
	}
	if _, err := b.rt.GetLinkCard(ctx, anchor, token, sumOf([]byte("another"))); !errors.Is(err, node.ErrNoLinkCard) {
		t.Fatalf("a sum nothing has: %v", err)
	}
	if err := a.rt.DropLinkCard(ctx, "contact"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.rt.GetLinkCard(ctx, anchor, token, sumOf(first)); !errors.Is(err, node.ErrNoLinkCard) {
		t.Fatalf("after the revocation: %v", err)
	}
	_, next, err := a.rt.PutLinkCard(ctx, "contact", first)
	if err != nil || next == token {
		t.Fatalf("the next link has a new token: %v", err)
	}
}
