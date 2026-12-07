package node

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/chat"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// ANCHOR-CARD-FALLBACK-1: an anchor named by a record with no card, and none in the book, is looked up in the DHT.

// retryTold is the handler of the letters of members; it counts the times the node told it a card came.
type retryTold struct {
	chat.MemberHandler
	n *atomic.Int32
}

func (r retryTold) RetryLetters() { r.n.Add(1) }

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("not yet: %s", what)
}

func TestAnAnchorWithNoCardAnywhereIsLookedUpInTheDHTAndTheLettersAreToldWhenItCame(t *testing.T) {
	t.Parallel()
	r, book, card := dialedCard(t, objects.RoleServer, objects.FlagMailbox, objects.ScopePublic)
	r.ctx = context.Background()
	var told, asked atomic.Int32
	r.cfg.ChatMembers = retryTold{n: &told}
	r.anchorLookup = func(_ context.Context, node [32]byte) ([]*objects.Card, error) {
		asked.Add(1)
		if node != card.NodeID {
			t.Errorf("asked for %x", node[:4])
		}
		return []*objects.Card{card}, nil
	}
	if _, _, ok := r.namedRelay(card.NodeID, card.HsKey.Key(), nil); ok {
		t.Fatal("named at once with no card at hand")
	}
	waitFor(t, "the card in the book", func() bool { return book.Latest(card.DeviceID) != nil })
	waitFor(t, "the letters told", func() bool { return told.Load() > 0 })
	if _, _, ok := r.namedRelay(card.NodeID, card.HsKey.Key(), nil); !ok {
		t.Fatal("not named after the card came")
	}
	if asked.Load() != 1 {
		t.Fatalf("the DHT was asked %d times", asked.Load())
	}
}

func TestADHTCardOfAnotherNodeOrKeyIsNotTaken(t *testing.T) {
	t.Parallel()
	r, book, card := dialedCard(t, objects.RoleServer, objects.FlagMailbox, objects.ScopePublic)
	r.ctx = context.Background()
	var asked atomic.Int32
	r.anchorLookup = func(context.Context, [32]byte) ([]*objects.Card, error) {
		asked.Add(1)
		return []*objects.Card{card}, nil
	}
	other := card.HsKey.Key()
	other = append([]byte(nil), other...)
	other[0] ^= 0xff // the record names another handshake key
	r.namedRelay(card.NodeID, other, nil)
	waitFor(t, "the DHT asked", func() bool { return asked.Load() == 1 })
	time.Sleep(50 * time.Millisecond)
	if book.Latest(card.DeviceID) != nil {
		t.Fatal("a card with another handshake key was kept")
	}
}

func TestTheDHTIsNotAskedAgainForTheSameAnchorAtOnce(t *testing.T) {
	t.Parallel()
	r, _, card := dialedCard(t, objects.RoleServer, objects.FlagMailbox, objects.ScopePublic)
	r.ctx = context.Background()
	var asked atomic.Int32
	r.anchorLookup = func(context.Context, [32]byte) ([]*objects.Card, error) {
		asked.Add(1)
		return nil, context.DeadlineExceeded
	}
	for i := 0; i < 5; i++ {
		r.namedRelay(card.NodeID, card.HsKey.Key(), nil)
		time.Sleep(10 * time.Millisecond)
	}
	waitFor(t, "asked", func() bool { return asked.Load() >= 1 })
	if asked.Load() != 1 {
		t.Fatalf("asked %d times in a row", asked.Load())
	}
}
