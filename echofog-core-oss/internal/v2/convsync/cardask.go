package convsync

import (
	"bytes"
	"context"
	"math/rand/v2"
	"time"

	"github.com/echofog/echofog-core/internal/ratelimit"
	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// The question to the neighbours "who has the card of this anchor?" (ANCHOR-CARD-ASK, services.md §11.3). A letter to a
// member whose anchor has no card here waits (waiting.go); while it waits the node asks, over the sessions it has, the
// members of the same space for the card. A neighbour answers only when some record of the space names that anchor and
// it holds the card, and answers with the card as its owner signed it: the asker verifies the signature (Config.TakeCard),
// so a neighbour cannot make one up. Having none is silence, never "no".

const (
	// cardAskEvery is the least time between two questions about the same anchor.
	cardAskEvery = time.Minute
	// cardAskNeighbours is how many neighbours one question goes to: chosen at random among those with a session not
	// asked yet about this anchor; once all were asked, the turn starts again.
	cardAskNeighbours = 3
	// cardAskWait is how long an answer is awaited; one after that is not looked at.
	cardAskWait = 2 * time.Minute
	// cardAskRate is how many questions one peer may put in a minute.
	cardAskRate = 10
	// maxCardAsks bounds the questions kept.
	maxCardAsks = 256
)

type anchorKey [64]byte // node ID and handshake key of the anchor

type askedPeer struct {
	peer [32]byte
	key  anchorKey
}

type cardAsks struct {
	last    map[anchorKey]time.Time         // when each anchor was last asked about
	turn    map[anchorKey]map[[32]byte]bool // whom it was already asked of in this turn round the neighbours
	pending map[askedPeer]time.Time         // whom was asked, until when an answer is taken
	limit   *ratelimit.Keyed[[32]byte]
}

func newCardAsks() cardAsks {
	return cardAsks{
		last: map[anchorKey]time.Time{}, pending: map[askedPeer]time.Time{}, turn: map[anchorKey]map[[32]byte]bool{},
		limit: ratelimit.NewKeyed[[32]byte](float64(cardAskRate)/60, cardAskRate, 4096),
	}
}

func keyOf(node, hs []byte) anchorKey {
	var k anchorKey
	copy(k[:32], node)
	copy(k[32:], hs)
	return k
}

// askCards asks for the cards of the anchors of a member that the sender holds none of.
func (e *Engine) askCards(c convlog.Conv, to chat.MemberAddress) {
	for _, q := range to.Queues {
		if len(q.Offered) == 0 {
			e.askCard(c, to.Node, q.Relay, q.HS)
		}
	}
}

// nextNeighbours picks whom to ask now among the members with a session, and notes them in asked.
func nextNeighbours(live [][32]byte, asked map[[32]byte]bool) [][32]byte {
	var left [][32]byte
	for _, p := range live {
		if !asked[p] {
			left = append(left, p)
		}
	}
	if len(left) == 0 {
		clear(asked)
		left = live
	}
	rand.Shuffle(len(left), func(i, j int) { left[i], left[j] = left[j], left[i] })
	left = left[:min(len(left), cardAskNeighbours)]
	for _, p := range left {
		asked[p] = true
	}
	return left
}

// askCard asks up to three members of c who have a session with this node for the card of the anchor (node, hs); except is
// the member the letter is for, who has not got it by the very case.
func (e *Engine) askCard(c convlog.Conv, except, node [32]byte, hs []byte) {
	if e.cfg.TakeCard == nil || e.cfg.Members == nil || len(hs) != 32 {
		return
	}
	k := keyOf(node[:], hs)
	now := e.now()
	var live [][32]byte
	for _, pub := range e.cfg.Members(c) {
		if n := NodeOf(pub); pub != e.cfg.Pub && n != except && e.live(n) {
			live = append(live, n)
		}
	}
	e.mu.Lock()
	if e.stopped || len(live) == 0 || now.Sub(e.cardq.last[k]) < cardAskEvery {
		e.mu.Unlock()
		return
	}
	if len(e.cardq.last) >= maxCardAsks || len(e.cardq.pending) >= maxCardAsks {
		for key, t := range e.cardq.last {
			if now.Sub(t) >= cardAskWait { // no letter has asked since: its turn is over too
				delete(e.cardq.last, key)
				delete(e.cardq.turn, key)
			}
		}
		for key, t := range e.cardq.pending {
			if !now.Before(t) {
				delete(e.cardq.pending, key)
			}
		}
		if len(e.cardq.last) >= maxCardAsks || len(e.cardq.pending) >= maxCardAsks {
			e.mu.Unlock()
			return
		}
	}
	e.cardq.last[k] = now
	if e.cardq.turn[k] == nil {
		e.cardq.turn[k] = map[[32]byte]bool{}
	}
	peers := nextNeighbours(live, e.cardq.turn[k])
	for _, p := range peers {
		e.cardq.pending[askedPeer{p, k}] = now.Add(cardAskWait)
	}
	e.mu.Unlock()
	b, err := convlog.EncodeSync(&convlog.Sync{M: &convlog.Sync_CardAsk{CardAsk: &convlog.CardAsk{
		Conv: bytes.Clone(c.ID[:]), Node: bytes.Clone(node[:]), Hs: bytes.Clone(hs)}}})
	if err != nil {
		return
	}
	for _, p := range peers {
		ctx, cancel := context.WithTimeout(context.Background(), letterTimeout)
		_ = e.send(ctx, p, &chatpb.PersonalMessageProto{ConvSync: b})
		cancel()
	}
}

// onCardAsk answers a neighbour who asks for a card: only a participant of the space, only about an anchor some record of
// the space names, only with a card this node holds; in every other case nothing.
func (e *Engine) onCardAsk(ctx context.Context, from, pub [32]byte, a *convlog.CardAsk) {
	if e.cfg.CardOf == nil || e.cfg.Groups == nil || len(a.Conv) != len(convlog.ConvID{}) || len(a.Node) != 32 || len(a.Hs) != 32 {
		return
	}
	if !e.cardq.limit.AllowAt(from, 1, e.now()) {
		return
	}
	c, ok := e.cfg.Groups(convlog.ConvID(a.Conv))
	if !ok || c.Kind != convlog.KindGroup || !e.log.Participant(c, peerIDOf(pub)) {
		return
	}
	named := false
	for _, r := range e.log.Reaches(c) {
		for _, m := range r.Anchors {
			named = named || (bytes.Equal(m.Node, a.Node) && bytes.Equal(m.HS, a.Hs))
		}
	}
	if !named {
		return // nothing is told of an anchor of nobody here
	}
	card := e.cfg.CardOf([32]byte(a.Node), a.Hs)
	if len(card) == 0 || len(card) > convlog.MaxAnchorCard {
		return
	}
	b, err := convlog.EncodeSync(&convlog.Sync{M: &convlog.Sync_CardAnswer{CardAnswer: &convlog.CardAnswer{
		Conv: a.Conv, Node: a.Node, Hs: a.Hs, Card: card}}})
	if err == nil {
		_ = e.send(ctx, from, &chatpb.PersonalMessageProto{ConvSync: b})
	}
}

// onCardAnswer takes the card a neighbour sends, once, when this node asked it about that anchor not long ago. TakeCard
// verifies the signature; a card that does not is dropped, and the letters go on waiting.
func (e *Engine) onCardAnswer(from [32]byte, a *convlog.CardAnswer) {
	if e.cfg.TakeCard == nil || len(a.Node) != 32 || len(a.Hs) != 32 || len(a.Card) == 0 || len(a.Card) > convlog.MaxAnchorCard {
		return
	}
	k := askedPeer{from, keyOf(a.Node, a.Hs)}
	e.mu.Lock()
	until, ok := e.cardq.pending[k]
	delete(e.cardq.pending, k) // one answer for one question
	e.mu.Unlock()
	if !ok || !e.now().Before(until) {
		return
	}
	if e.cfg.TakeCard(a.Card, [32]byte(a.Node), a.Hs) {
		e.spawn(e.RetryLetters) // the session that brought the card is not held for the letters
	}
}
