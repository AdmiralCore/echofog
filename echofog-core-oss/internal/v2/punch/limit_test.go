package punch

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

// One target IP gets 4 attempts an hour from the whole node, whoever names it (services.md §6.4
// step 8): a relay that lies in PEER_ADDR cannot turn the node into a source of traffic at a victim.
func TestTargetBudgetFourAttemptsAnHourForOneAddress(t *testing.T) {
	clock := newFakeClock()
	b := NewTargetBudget(clock)
	ip, other := netip.MustParseAddr("203.0.113.5"), netip.MustParseAddr("203.0.113.6")
	for i := range MaxAttemptsPerTarget {
		if !b.Take(ip) {
			t.Fatalf("attempt %d refused", i+1)
		}
		clock.Advance(time.Minute)
	}
	if b.Take(ip) {
		t.Fatal("a fifth attempt within the hour")
	}
	if b.Take(netip.MustParseAddr("::ffff:203.0.113.5")) {
		t.Fatal("the mapped form of the same address counts apart")
	}
	if !b.Take(other) {
		t.Fatal("another address is refused")
	}
	// the first attempt leaves the window an hour after it was made, not the whole count at once
	clock.Advance(time.Hour - MaxAttemptsPerTarget*time.Minute + time.Second)
	if !b.Take(ip) {
		t.Fatal("still refused an hour after the first attempt")
	}
	if b.Take(ip) {
		t.Fatal("two attempts came back at once")
	}
}

// The table is bounded; when it is full of addresses still inside their hour, a new one is refused
// rather than counted nowhere.
func TestTargetBudgetFailsClosedWhenFull(t *testing.T) {
	clock := newFakeClock()
	b := NewTargetBudget(clock)
	for i := range maxBudgetTargets {
		if !b.Take(netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)})) {
			t.Fatalf("address %d refused", i)
		}
	}
	if b.Take(netip.MustParseAddr("203.0.113.200")) {
		t.Fatal("an address beyond the table was let through")
	}
	clock.Advance(time.Hour + time.Second)
	if !b.Take(netip.MustParseAddr("203.0.113.200")) {
		t.Fatal("the table did not empty after the hour")
	}
}

// exhaust takes every attempt ip has; bounded, so that a budget that counts nothing fails the test
// and does not hang it.
func exhaust(b *TargetBudget, ip string) {
	for range MaxAttemptsPerTarget {
		b.Take(netip.MustParseAddr(ip))
	}
}

// The initiator sends no Init to an address the node has used up.
func TestInitiatorSendsNothingToAUsedUpAddress(t *testing.T) {
	var budget *TargetBudget
	r := newRig(t, Initiator, func(c *Config) { budget = NewTargetBudget(c.Clock); c.Budget = budget })
	exhaust(budget, "203.0.113.5")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = r.eng.Run(ctx) }()
	nonce := offerNonce(t, r)
	r.eng.HandleControl(offerFrame(nonce, "203.0.113.5:61000"))
	for range 20 {
		r.clk.Advance(time.Second)
		time.Sleep(2 * time.Millisecond)
	}
	if n := r.net.dialCount(); n != 0 {
		t.Fatalf("%d Init dials to an address that was used up", n)
	}
	if n := len(r.link.frames(frame.TypePunchSync)); n != 0 {
		t.Fatalf("%d PUNCH_SYNC with no target left", n)
	}
}

// The responder sends no junk to it either.
func TestResponderSendsNoJunkToAUsedUpAddress(t *testing.T) {
	var budget *TargetBudget
	r := newRig(t, Responder, func(c *Config) { budget = NewTargetBudget(c.Clock); c.Budget = budget })
	exhaust(budget, "203.0.113.5")
	r.eng.HandleControl(offerFrame(7, "203.0.113.5:61000"))
	r.eng.HandleControl(syncFrame(7))
	for range 20 {
		r.clk.Advance(100 * time.Millisecond)
		time.Sleep(2 * time.Millisecond)
	}
	if got := r.net.junkSnapshot(); len(got) != 0 {
		t.Fatalf("%d junk datagrams to an address that was used up", len(got))
	}
}

// A side that may not punch answers an offer with an empty one: no address, no NAT, nothing sent.
// The other side does not wait, and does not learn which condition failed (services.md §6.4).
func TestResponderThatMayNotPunchAnswersEmpty(t *testing.T) {
	r := newRig(t, Responder, func(c *Config) { c.Allowed = func() bool { return false } })
	r.eng.HandleControl(offerFrame(9, "203.0.113.5:61000"))
	r.eng.HandleControl(offerFrame(10, "203.0.113.5:61000"))
	got := r.link.frames(frame.TypePunchOffer)
	if len(got) != 1 {
		t.Fatalf("%d answers, want one (one per 30 s)", len(got))
	}
	o, err := frame.ParsePunchOffer(got[0].payload)
	if err != nil || o.Nonce != 9 || len(o.Addrs) != 0 || o.Nat != 0 || o.PortLo != 0 || o.PortHi != 0 || o.Samples != 0 || o.Mode != 0 {
		t.Fatalf("answer %+v, %v: want the nonce and nothing else", o, err)
	}
	r.eng.HandleControl(syncFrame(9))
	r.clk.Advance(time.Second)
	time.Sleep(20 * time.Millisecond)
	if n := len(r.net.junkSnapshot()); n != 0 {
		t.Fatalf("%d junk datagrams from a side that may not punch", n)
	}
}
