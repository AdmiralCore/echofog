package mailbox

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"
)

func TestADrainingRelayTakesNoNewQueueButFillsTheLiveOnes(t *testing.T) {
	f := newFixture(t, nil)
	p := f.peer(1)
	f.create(t, p, 1, false, 0)
	f.srv.SetDraining(true)

	other := bytes.Repeat([]byte{0x91}, QueueSize)
	_, err := f.srv.CreateQueue(p, QueueCreate{Req: 1, Queue: other, AuthKey: f.authKey(), TTL: 1})
	if !errors.Is(err, ErrRefused) {
		t.Fatalf("a new queue on a draining relay: %v", err)
	}
	if st, _ := f.deposit(t, p, []byte("late mail"), 0); st != StatusStored {
		t.Fatalf("a deposit into a live queue: %d", st)
	}
	if items, _ := f.fetch(t, p, nil, 10, 0); len(items) != 1 {
		t.Fatalf("fetched %d items", len(items))
	}
	st, err := f.srv.Forward(context.Background(), f.otherPeer(2), Forward{Req: 1, Relay: bytes.Repeat([]byte{7}, 32), Sealed: []byte("x")})
	if err != nil || st != StatusRefused {
		t.Fatalf("forwarding while draining: %d %v", st, err)
	}

	f.clock.Advance(25 * time.Hour)
	if st, _ := f.deposit(t, p, []byte("too late"), 0); st != StatusUnknownQueue {
		t.Fatalf("a deposit after the term of the queue: %d", st)
	}
	f.srv.SetDraining(false)
	f.create(t, p, 1, false, 0)
}

func TestTheDailyTrafficCap(t *testing.T) {
	f := newFixture(t, func(c *Config) { c.Limits = &Limits{TrafficBytesPerDay: 10} })
	p := f.peer(1)
	f.create(t, p, 7, false, 0)
	if st, _ := f.deposit(t, p, []byte("sixsix"), 0); st != StatusStored {
		t.Fatalf("the first deposit: %d", st)
	}
	if st, _ := f.deposit(t, p, []byte("more!!"), 0); st != StatusFull {
		t.Fatalf("a deposit above the cap: %d", st)
	}
	// what is fetched counts too, and mail still leaves after the cap
	for i := 0; i < 2; i++ {
		if items, _ := f.fetch(t, p, nil, 10, 0); len(items) != 1 {
			t.Fatalf("fetch %d gave %d items", i, len(items))
		}
	}
	if st, _ := f.deposit(t, p, []byte("1"), 0); st != StatusFull {
		t.Fatalf("a deposit after the fetches: %d", st)
	}
	f.clock.Advance(24 * time.Hour)
	if st, _ := f.deposit(t, p, []byte("next day"), 0); st != StatusStored {
		t.Fatalf("the next day: %d", st)
	}
}

func TestVolunteerLimitsAreBelowAnAnchors(t *testing.T) {
	v, a := VolunteerLimits(200<<20, 1<<30), AnchorLimits()
	// private and public mail are counted apart, so each gets half of the disk
	if v.TotalBytes != 100<<20 || v.TrafficBytesPerDay != 1<<30 {
		t.Fatalf("%+v", v)
	}
	if v.PrivateItems >= a.PrivateItems || v.PrivateBytes >= a.PrivateBytes || v.QueuesPerNode >= a.QueuesPerNode ||
		v.MaxWaiters >= a.MaxWaiters || v.NewSessionsPerSecond >= a.NewSessionsPerSecond || v.ItemTTL > a.ItemTTL {
		t.Fatalf("%+v", v)
	}
	// an owner who names nothing gets the defaults, never "no limit"
	if d := VolunteerLimits(0, 0); d.TotalBytes <= 0 || d.TrafficBytesPerDay <= 0 {
		t.Fatalf("%+v", d)
	}
}
