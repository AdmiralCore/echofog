package session_test

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// capRig is a card book with a small ceiling and a set of accounts that are contacts.
type capRig struct {
	t        *testing.T
	kv       *memKV
	book     *session.CardBook
	nodes    []*testNode
	cards    []*objects.Card
	contacts map[[32]byte]bool
}

func newCapRig(t *testing.T, ceiling, accounts int) *capRig {
	t.Helper()
	r := &capRig{t: t, kv: newMemKV(), contacts: map[[32]byte]bool{}}
	book, err := session.OpenCardBook(r.kv)
	if err != nil {
		t.Fatal(err)
	}
	r.book = book
	book.SetMaxCards(ceiling)
	book.SetProtected(func(node [32]byte) bool { return r.contacts[node] })
	now := time.Now()
	suites := []uint16{handshake.SuiteXK, handshake.SuiteXX}
	for i := 0; i < accounts; i++ {
		n := newTestNode(t)
		r.nodes = append(r.nodes, n)
		r.cards = append(r.cards, verifyCard(t, n.card(t, objects.ScopePeer, suites, 10, uint64(now.Add(24*time.Hour).Unix())), now))
	}
	return r
}

func (r *capRig) add(i int) {
	r.t.Helper()
	if _, err := r.book.Add(r.cards[i]); err != nil {
		r.t.Fatalf("Add %d: %v", i, err)
	}
}

func (r *capRig) contact(i int) { r.contacts[r.cards[i].NodeID] = true }

func (r *capRig) has(i int) bool {
	return r.book.Get(r.cards[i].DeviceID, objects.ScopePeer, nil) != nil
}

func (r *capRig) records(prefix byte) int {
	r.t.Helper()
	es, err := r.kv.Scan([]byte{prefix}, 1000)
	if err != nil {
		r.t.Fatal(err)
	}
	return len(es)
}

// Beyond the ceiling the oldest cards of people who are not contacts go first.
func TestCardBookCapEvictsNonContactsOldestFirst(t *testing.T) {
	r := newCapRig(t, 4, 6)
	r.contact(0)
	r.contact(1)
	for i := range r.cards {
		r.add(i)
	}
	for i, want := range []bool{true, true, false, false, true, true} {
		if got := r.has(i); got != want {
			t.Errorf("card %d kept = %v, want %v", i, got, want)
		}
	}
}

// A card the node has just used for a dial counts as young.
func TestCardBookCapKeepsTheCardInUse(t *testing.T) {
	r := newCapRig(t, 3, 4)
	for i := 0; i < 3; i++ {
		r.add(i)
	}
	if r.book.Latest(r.cards[0].DeviceID) == nil { // the oldest is looked up
		t.Fatal("the card is missing before the ceiling is reached")
	}
	r.add(3)
	if !r.has(0) || r.has(1) {
		t.Fatalf("kept: 0=%v 1=%v, want 0 kept (in use) and 1 evicted", r.has(0), r.has(1))
	}
}

// Contacts go last: only when nothing else is left does the oldest contact give way.
func TestCardBookCapEvictsContactsLast(t *testing.T) {
	r := newCapRig(t, 2, 4)
	for i := 0; i < 3; i++ {
		r.contact(i)
	}
	for i := range r.cards {
		r.add(i)
	}
	if r.has(0) || r.has(1) || !r.has(2) || !r.has(3) {
		t.Fatalf("kept 0=%v 1=%v 2=%v 3=%v, want the two newest only", r.has(0), r.has(1), r.has(2), r.has(3))
	}
}

// What is evicted leaves the store too, with the device list of an account that has no card left: a restart does not
// bring it back.
func TestCardBookCapEvictionIsPersisted(t *testing.T) {
	r := newCapRig(t, 3, 6)
	r.contact(0)
	for i := range r.cards {
		r.add(i)
	}
	if got := r.records('c'); got != 3 {
		t.Fatalf("%d card records in the store, want 3", got)
	}
	if got := r.records('l'); got > 3 {
		t.Fatalf("%d device lists in the store, want at most 3", got)
	}
	again, err := session.OpenCardBook(r.kv)
	if err != nil {
		t.Fatal(err)
	}
	for i := range r.cards {
		if got, want := again.Get(r.cards[i].DeviceID, objects.ScopePeer, nil) != nil, r.has(i); got != want {
			t.Errorf("card %d after a restart = %v, before = %v", i, got, want)
		}
	}
}

// Lowering the ceiling, or opening a store that holds more than it, brings the book down to it.
func TestCardBookCapAppliesOnOpenAndOnLowering(t *testing.T) {
	r := newCapRig(t, 100, 5)
	for i := range r.cards {
		r.add(i)
	}
	r.book.SetMaxCards(2)
	if got := r.records('c'); got != 2 {
		t.Fatalf("%d card records after lowering the ceiling, want 2", got)
	}
	book, err := session.OpenCardBook(r.kv)
	if err != nil {
		t.Fatal(err)
	}
	book.SetMaxCards(1)
	if got := r.records('c'); got != 1 {
		t.Fatalf("%d card records after reopening with ceiling 1, want 1", got)
	}
}

func TestCardBookCapDefault(t *testing.T) {
	book, err := session.OpenCardBook(newMemKV())
	if err != nil {
		t.Fatal(err)
	}
	if got := book.MaxCards(); got != session.DefaultMaxCards || got < 1000 {
		t.Fatalf("default ceiling %d, want DefaultMaxCards (%d, at least 1000)", got, session.DefaultMaxCards)
	}
}
