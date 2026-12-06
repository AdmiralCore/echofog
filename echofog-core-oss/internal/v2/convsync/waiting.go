package convsync

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"log/slog"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// A letter to a member whose anchor has no card here (ANCHOR-CARD-FALLBACK-1). The record of a member may name its anchor
// by node ID and key only, with no card, and the node of the sender may hold none: no key, no deposit. The card is looked
// for in this order: the book of the node (what the sender holds), the card in the record of the member, the card in the
// record of another member of the space that names the same anchor (neighbourCards), and the DHT (the node asks it on its
// own, node/anchorcard.go). Until one of them gives it the letter is not lost and not an error: it waits here and is
// tried again; once its life is out it is let go, and the next comparison of the log brings the event as it always does.

const (
	// maxParked bounds the letters that wait.
	maxParked = 256
	// parkedLife is how long a letter waits before it is let go.
	parkedLife = time.Hour
	// retryFirst and retryLast bound the pause between two tries (doubling).
	retryFirst = 5 * time.Second
	retryLast  = 5 * time.Minute
)

type parkedLetter struct {
	conv   convlog.Conv
	node   [32]byte
	pm     *chatpb.PersonalMessageProto
	unsent func()
	until  time.Time
}

type parkedLetters struct {
	list  []*parkedLetter
	tries int  // rounds since a letter was last put in or sent
	timer bool // a retry is scheduled
}

// WaitingLetters is how many letters wait for the card of the anchor of their member.
func (e *Engine) WaitingLetters() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.parked.list)
}

// park keeps a letter that found no card; false: too many wait already.
func (e *Engine) park(c convlog.Conv, node [32]byte, pm *chatpb.PersonalMessageProto, unsent func()) bool {
	e.mu.Lock()
	if e.stopped || len(e.parked.list) >= maxParked {
		e.mu.Unlock()
		return false
	}
	e.parked.list = append(e.parked.list, &parkedLetter{conv: c, node: node, pm: pm, unsent: unsent, until: e.now().Add(parkedLife)})
	first := !e.parked.timer
	e.parked.timer = true
	if first {
		e.parked.tries = 0
	}
	e.mu.Unlock()
	slog.Info("convsync: a letter waits for the card of the anchor of its member", "node", short(node))
	if first {
		e.after(retryFirst, e.retryParked)
	}
	return true
}

func short(n [32]byte) string { return hex.EncodeToString(n[:2]) }

// RetryLetters tries the waiting letters now (the node calls it when a card of an anchor arrives).
func (e *Engine) RetryLetters() { e.retryParked() }

// retryParked sends every waiting letter again to the address the log gives now; those whose life is out are let go.
func (e *Engine) retryParked() {
	e.mu.Lock()
	list := e.parked.list
	e.parked.list = nil
	e.parked.timer = false
	stopped := e.stopped
	e.mu.Unlock()
	if stopped {
		return
	}
	now := e.now()
	var keep []*parkedLetter
	for _, p := range list {
		if !now.Before(p.until) {
			if p.unsent != nil {
				p.unsent() // the comparison of the log brings the event
			}
			continue
		}
		var to chat.MemberAddress
		found := false
		for _, a := range e.addresses(p.conv) {
			if a.Node == p.node {
				to, found = a, true
			}
		}
		if !found {
			if p.unsent != nil {
				p.unsent()
			}
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), letterTimeout)
		err := e.cfg.Letters.SendMember(ctx, to, p.pm)
		cancel()
		switch {
		case err == nil:
		case errors.Is(err, chat.ErrAnchorUnknown):
			keep = append(keep, p)
			e.askCards(p.conv, to)
		default:
			LogUnsent(p.node, p.pm, err)
			if p.unsent != nil {
				p.unsent()
			}
		}
	}
	if len(keep) == 0 {
		return
	}
	e.mu.Lock()
	e.parked.list = append(keep, e.parked.list...)
	again := !e.parked.timer && !e.stopped
	e.parked.timer = e.parked.timer || again
	e.parked.tries++
	d := min(retryFirst<<min(e.parked.tries, 8), retryLast)
	e.mu.Unlock()
	if again {
		e.after(d, e.retryParked)
	}
}

// neighbourCards are the cards of anchors that the records of the members of a space carry, by node ID and key of the
// anchor: a member whose own record has none may name an anchor another member names with its card.
func neighbourCards(reaches map[[32]byte]convlog.Reach) map[[64]byte][]byte {
	out := map[[64]byte][]byte{}
	for _, r := range reaches {
		for _, m := range r.Anchors {
			if len(m.Card) == 0 || len(m.Node) != 32 || len(m.HS) != 32 {
				continue
			}
			var k [64]byte
			copy(k[:32], m.Node)
			copy(k[32:], m.HS)
			if _, ok := out[k]; !ok {
				out[k] = m.Card
			}
		}
	}
	return out
}

// offeredCard is the card of the anchor m of a record: its own, or one a neighbour carries (the receiver verifies it).
func offeredCard(m convlog.ReachMail, cards map[[64]byte][]byte) []byte {
	if len(m.Card) > 0 {
		return m.Card
	}
	if len(m.Node) != 32 || len(m.HS) != 32 {
		return nil
	}
	var k [64]byte
	copy(k[:32], m.Node)
	copy(k[32:], m.HS)
	return bytes.Clone(cards[k])
}
