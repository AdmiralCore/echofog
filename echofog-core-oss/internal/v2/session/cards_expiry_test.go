package session_test

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// CHAT-ADDR-1: the persistent card book judges the expiry of a card by its clock, on every read and after a
// restart; a contact's expired card is not returned either, and the live cards keep working.
func TestCardBookExpiryByClock(t *testing.T) {
	kv := newMemKV()
	base := time.Now()
	now := base
	book, err := session.OpenCardBookAt(kv, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	suites := []uint16{handshake.SuiteXK, handshake.SuiteXX}
	short, long := newTestNode(t), newTestNode(t)
	cShort := verifyCard(t, short.card(t, objects.ScopePeer, suites, 10, uint64(base.Add(24*time.Hour).Unix())), base)
	cLong := verifyCard(t, long.card(t, objects.ScopePeer, suites, 10, uint64(base.Add(6*24*time.Hour).Unix())), base)
	book.SetProtected(func(n [32]byte) bool { return n == cShort.NodeID })
	for _, c := range []*objects.Card{cShort, cLong} {
		if _, err := book.Add(c); err != nil {
			t.Fatal(err)
		}
	}
	if book.Latest(cShort.DeviceID) == nil || book.Latest(cLong.DeviceID) == nil {
		t.Fatal("fresh cards are not returned")
	}
	now = base.Add(2 * 24 * time.Hour)
	if book.Latest(cShort.DeviceID) != nil {
		t.Fatal("an expired card of a contact is dialled")
	}
	if got := book.LatestCards(0); len(got) != 1 || got[0].DeviceID != cLong.DeviceID {
		t.Fatalf("LatestCards: %d cards", len(got))
	}
	if book.Get(cLong.DeviceID, objects.ScopePeer, nil) == nil {
		t.Fatal("a live card was dropped")
	}
	// after a restart the same clock gives the same answer
	book2, err := session.OpenCardBookAt(kv, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if book2.Latest(cShort.DeviceID) != nil || book2.Latest(cLong.DeviceID) == nil {
		t.Fatal("the restarted book judges expiry differently")
	}
}
