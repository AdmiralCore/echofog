package objects

import (
	"testing"
	"time"

	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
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
	// Everything that expires is dated from the clock of the run, so the fixture never goes stale.
	now := time.Now()
	issued := uint64(now.Unix())
	devices, err := SealDeviceList(f.account, issued, issued+30*day,
		&pb.DeviceList{Devices: []*pb.Device{{Key: f.device.Public(), Added: issued, Flags: DevicePrimary}}})
	if err != nil {
		t.Fatal(err)
	}
	c := f.public(t)
	c.Devices = devices
	for _, m := range c.MaskKeys {
		m.NotAfter = issued + day
	}
	card, err := VerifyCard(sealBody(t, f.device, issued, issued+day, c), now)
	if err != nil {
		t.Fatal(err)
	}
	book := NewCardBook()
	if _, err := book.Add(card); err != nil {
		t.Fatal(err)
	}
	if book.Latest(card.DeviceID) == nil {
		t.Fatal("an unexpired card was not returned")
	}
}
