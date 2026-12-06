package node

import (
	"context"
	"errors"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// The DHT as a place to find the card of an anchor of a member (ANCHOR-CARD-FALLBACK-1). The order of the search for the
// card of an anchor that the record of a member names: the card book of the node, the card in the record of the member
// (namedRelay), the card in the record of another member of the space (convsync/waiting.go), and, here, the DHT: the
// account of the anchor is resolved by its node ID and the card of that node and handshake key is taken from its devices.
// The DHT is asked in the background: the letter waits (convsync) and is sent again when the card is kept.

const (
	// anchorDHTTimeout bounds one look-up.
	anchorDHTTimeout = 20 * time.Second
	// anchorDHTPause is the pause before the same anchor is asked for again.
	anchorDHTPause = 2 * time.Minute
	// maxDHTAsked bounds the anchors remembered as asked.
	maxDHTAsked = 256
)

// lettersRetrier is the handler of the letters of members when it can send the waiting letters again.
type lettersRetrier interface{ RetryLetters() }

// lookupAnchor finds the cards of the account behind an anchor's node ID: the DHT in a running node.
func (r *Runtime) lookupAnchor(ctx context.Context, node [32]byte) ([]*objects.Card, error) {
	if r.anchorLookup != nil {
		return r.anchorLookup(ctx, node)
	}
	cl := r.DHT()
	if cl == nil {
		return nil, errors.New("node: the DHT client is not running")
	}
	res, err := cl.Resolve(ctx, node)
	if err != nil {
		return nil, err
	}
	return res.Cards, nil
}

// wantAnchorDHT asks the DHT, in the background, for the card of the anchor named by node ID and handshake key; the card
// found is verified, kept, and the waiting letters are told. One look-up per anchor per anchorDHTPause.
func (r *Runtime) wantAnchorDHT(node [32]byte, hs []byte) {
	if len(hs) != 32 || r.ctx == nil || r.ctx.Err() != nil || r.Background() == BackgroundSuspended {
		return
	}
	now := r.clock.Now()
	r.card.mu.Lock()
	if r.card.dhtAsked == nil {
		r.card.dhtAsked = map[[32]byte]time.Time{}
	}
	if at, ok := r.card.dhtAsked[node]; ok && now.Sub(at) < anchorDHTPause || r.card.dhtBusy[node] || len(r.card.dhtBusy) >= maxWantedAnchors {
		r.card.mu.Unlock()
		return
	}
	if len(r.card.dhtAsked) >= maxDHTAsked {
		for k, at := range r.card.dhtAsked { // the oldest half goes
			if now.Sub(at) >= anchorDHTPause {
				delete(r.card.dhtAsked, k)
			}
		}
	}
	r.card.dhtAsked[node] = now
	if r.card.dhtBusy == nil {
		r.card.dhtBusy = map[[32]byte]bool{}
	}
	r.card.dhtBusy[node] = true
	r.card.mu.Unlock()
	named := SignedAnchor{Node: node, HS: [32]byte(hs)}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer func() {
			r.card.mu.Lock()
			delete(r.card.dhtBusy, node)
			r.card.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(r.ctx, anchorDHTTimeout)
		defer cancel()
		cs, err := r.lookupAnchor(ctx, node)
		if err != nil {
			r.log.Debug("node: the DHT has no card of the anchor", "err", err)
			return
		}
		for _, c := range cs {
			if c == nil || !anchorCard(c) || cardOfListed([]*objects.Card{c}, named) == nil {
				continue
			}
			if _, err := objects.VerifyCard(c.Env.Raw, r.clock.Now()); err != nil {
				continue
			}
			if r.keepMailboxCard(c) { // which tells the waiting chats and letters
				return
			}
		}
	}()
}

// retryLetters tells the letters of members that wait that a card came.
func (r *Runtime) retryLetters() {
	if h, ok := any(r.cfg.ChatMembers).(lettersRetrier); ok {
		h.RetryLetters()
	}
}

// AnchorCardOf is the signed card of the anchor (node, hs) as this node holds it, to be handed to a neighbour that asks.
func (r *Runtime) AnchorCardOf(node [32]byte, hs []byte) []byte {
	if len(hs) != 32 {
		return nil
	}
	c := cardOfListed(r.cardBook.LatestCards(0), SignedAnchor{Node: node, HS: [32]byte(hs)})
	if c == nil || !anchorCard(c) {
		return nil // only the public card of a server that keeps mail travels this way
	}
	return c.Env.Raw
}

// TakeAnchorCard keeps the card of the anchor (node, hs) a neighbour sent, if its signature holds.
func (r *Runtime) TakeAnchorCard(envelope []byte, node [32]byte, hs []byte) bool {
	if len(hs) != 32 {
		return false
	}
	return r.takeAnchorCard(envelope, SignedAnchor{Node: node, HS: [32]byte(hs)}) != nil
}

// takeAnchorCard verifies a card offered for the anchor named (the signature, the term, its node and key, a server that
// keeps mail) and keeps it; nil: refused.
func (r *Runtime) takeAnchorCard(envelope []byte, named SignedAnchor) *objects.Card {
	if len(envelope) == 0 || len(envelope) > convlog.MaxAnchorCard {
		return nil
	}
	got, err := objects.VerifyCard(envelope, r.clock.Now())
	if err != nil || !anchorCard(got) || cardOfListed([]*objects.Card{got}, named) == nil || !r.keepMailboxCard(got) {
		return nil
	}
	return got
}
