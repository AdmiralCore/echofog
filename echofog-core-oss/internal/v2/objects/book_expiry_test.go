package objects

import (
	"testing"
	"time"
)

// CHAT-ADDR-1: a card is not returned for dialling once it is expired by the rule of Verify.
func TestCardBookDoesNotReturnAnExpiredCard(t *testing.T) {
	f := newFixture(t)
	notAfter := fixedTime + 6*day
	card, err := VerifyCard(sealBody(t, f.device, fixedTime, notAfter, f.public(t)), vectorNow)
	if err != nil {
		t.Fatal(err)
	}
	var at time.Time
	book := NewCardBookAt(func() time.Time { return at })
	if _, err := book.Add(card); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		now  int64
		live bool
	}{
		{"fresh", int64(fixedTime), true},
		{"a second before not_after", int64(notAfter) - 1, true},
		{"at not_after (the grace of ClockSkew)", int64(notAfter), true},
		{"a second inside the grace", int64(notAfter) + ClockSkew - 1, true},
		{"at the end of the grace", int64(notAfter) + ClockSkew, false},
		{"long expired", int64(notAfter) + 10*int64(day), false},
	}
	for _, c := range cases {
		at = time.Unix(c.now, 0)
		if got := book.Latest(card.DeviceID) != nil; got != c.live {
			t.Errorf("%s: Latest live=%v, want %v", c.name, got, c.live)
		}
		if got := book.Get(card.DeviceID, ScopePublic, nil) != nil; got != c.live {
			t.Errorf("%s: Get live=%v, want %v", c.name, got, c.live)
		}
		if got := len(book.LatestCards()) == 1; got != c.live {
			t.Errorf("%s: LatestCards live=%v, want %v", c.name, got, c.live)
		}
	}
}

// The default clock is the wall clock: the cards of the existing tests keep working.
func TestCardBookDefaultClockIsTheWallClock(t *testing.T) {
	f := newFixture(t)
	card, err := VerifyCard(sealBody(t, f.device, fixedTime, uint64(time.Now().Add(time.Hour).Unix()), f.public(t)), time.Now())
	if err != nil {
		t.Skip("the fixture's card cannot be sealed at the wall clock: " + err.Error())
	}
	book := NewCardBook()
	if _, err := book.Add(card); err != nil {
		t.Fatal(err)
	}
	if book.Latest(card.DeviceID) == nil {
		t.Fatal("an unexpired card was not returned")
	}
}
