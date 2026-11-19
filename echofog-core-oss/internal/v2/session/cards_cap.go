package session

// DefaultMaxCards is the ceiling of the card book when nothing else is set.
const DefaultMaxCards = 4096

// SetMaxCards sets the ceiling of the card book. (stub: the red commit of STORE-1)
func (b *CardBook) SetMaxCards(n int) {}

// MaxCards is the ceiling of the card book.
func (b *CardBook) MaxCards() int { return 0 }

// SetProtected names the accounts whose cards go last. (stub)
func (b *CardBook) SetProtected(f func(node [32]byte) bool) {}
