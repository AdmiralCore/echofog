package session

import "github.com/echofog/echofog-core/internal/v2/keys"

// Revoked says the account removed the device: a list accepted of it named the key in revoked, or a takeover left the
// device out (objects.md §6). A list that merely lacks a device removes nobody, and what was removed stays so.
func (b *CardBook) Revoked(account, device [32]byte) bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	removed := b.book.Removed(account)
	b.mu.Unlock()
	for _, key := range removed {
		if k, err := keys.Parse(key); err == nil && k.ID() == device {
			return true
		}
	}
	return false
}

// SetOnList sets what is told, after the book took something of an account, that its device list may have changed.
func (b *CardBook) SetOnList(f func(account [32]byte)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.onList = f
}

func (b *CardBook) listTaken(account [32]byte) {
	b.mu.Lock()
	f := b.onList
	b.mu.Unlock()
	if f != nil {
		f(account)
	}
}
