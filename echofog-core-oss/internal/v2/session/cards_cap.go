package session

import (
	"sort"

	"github.com/echofog/echofog-core/internal/v2/objects"
)

// The card book keeps every card it ever accepted, and a node that meets many peers (a public relay, a long-lived
// desktop) would grow it without end. It has a ceiling: beyond it the card that was added or used longest ago goes
// first, and the cards of contacts go last, only when nothing else is left. The card that has just arrived is kept.

// DefaultMaxCards is the ceiling of the card book when nothing else is set.
const DefaultMaxCards = 4096

// SetMaxCards sets the ceiling of the card book and brings the book down to it; zero or less means DefaultMaxCards.
func (b *CardBook) SetMaxCards(n int) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if n <= 0 {
		n = DefaultMaxCards
	}
	b.maxCards = n
	b.enforceLocked(nil)
}

// MaxCards is the ceiling of the card book.
func (b *CardBook) MaxCards() int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ceilingLocked()
}

// SetProtected names the accounts whose cards go last (the contacts); nil: none.
func (b *CardBook) SetProtected(f func(node [32]byte) bool) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.protect = f
	b.mu.Unlock()
}

func (b *CardBook) ceilingLocked() int {
	if b.maxCards <= 0 {
		return DefaultMaxCards
	}
	return b.maxCards
}

func (b *CardBook) touchLocked(c *objects.Card) {
	b.tick++
	b.touched[string(cardRecord(c))] = b.tick
}

// enforceLocked evicts down to the ceiling; keep is a card that must stay (the one just added).
func (b *CardBook) enforceLocked(keep *objects.Card) {
	limit := b.ceilingLocked()
	cards := b.book.AllCards()
	// a big book is brought a little under the ceiling, so that the pass (a lookup of every account) is not repeated
	// on every card that arrives
	target := limit
	if limit >= 256 {
		target = limit - limit/16
	}
	if over := len(cards) - target; len(cards) > limit && over > 0 {
		type cand struct {
			c    *objects.Card
			prot bool
			t    uint64
		}
		cs := make([]cand, 0, len(cards))
		prot := map[[32]byte]bool{}
		for _, c := range cards {
			if c == keep {
				continue
			}
			p, seen := prot[c.NodeID]
			if !seen {
				p = b.protect != nil && b.protect(c.NodeID)
				prot[c.NodeID] = p
			}
			cs = append(cs, cand{c, p, b.touched[string(cardRecord(c))]})
		}
		sort.Slice(cs, func(i, j int) bool {
			if cs[i].prot != cs[j].prot {
				return !cs[i].prot
			}
			return cs[i].t < cs[j].t
		})
		for i := 0; i < over && i < len(cs); i++ {
			b.evictLocked(cs[i].c)
		}
	}
	if b.book.ListCount() > limit { // device lists that no card holds up
		for _, n := range b.book.ListsWithoutCards() {
			if b.book.ListCount() <= limit {
				break
			}
			if b.protect != nil && b.protect(n) {
				continue
			}
			b.book.DropList(n)
			_ = b.kv.Delete(listRecord(n))
		}
	}
}

func (b *CardBook) evictLocked(c *objects.Card) {
	key := cardRecord(c)
	gone := b.book.Remove(c)
	delete(b.touched, string(key))
	_ = b.kv.Delete(key)
	if gone {
		_ = b.kv.Delete(listRecord(c.NodeID))
	}
}
