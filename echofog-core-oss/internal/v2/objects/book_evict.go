package objects

// What the persistent card book needs to keep itself under a ceiling (STORE-1): the whole list of stored cards and
// a way to take one out. The rules of Add, Get and Latest are not touched.

// AllCards returns every stored card, live or not, in no particular order.
func (b *CardBook) AllCards() []*Card {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]*Card, 0, len(b.cards))
	for _, c := range b.cards {
		out = append(out, c)
	}
	return out
}

// Remove takes the card out of its slot if that slot still holds exactly it. It reports whether the
// account has no card left, in which case its device list is dropped too.
func (b *CardBook) Remove(c *Card) (accountGone bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	slot := cardSlot{c.DeviceID, c.Scope, string(c.Body.GetInviteId())}
	if b.cards[slot] != c {
		return false
	}
	delete(b.cards, slot)
	for _, other := range b.cards {
		if other.NodeID == c.NodeID {
			return false
		}
	}
	delete(b.lists, c.NodeID)
	return true
}

// ListsWithoutCards returns the accounts whose device list is stored but none of whose cards is.
func (b *CardBook) ListsWithoutCards() [][32]byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	have := make(map[[32]byte]bool, len(b.cards))
	for _, c := range b.cards {
		have[c.NodeID] = true
	}
	var out [][32]byte
	for n := range b.lists {
		if !have[n] {
			out = append(out, n)
		}
	}
	return out
}

// DropList forgets the device list of an account.
func (b *CardBook) DropList(node [32]byte) {
	b.mu.Lock()
	delete(b.lists, node)
	b.mu.Unlock()
}

// ListCount is the number of stored device lists.
func (b *CardBook) ListCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.lists)
}
