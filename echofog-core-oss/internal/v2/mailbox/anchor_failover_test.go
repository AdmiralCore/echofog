package mailbox

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// flaky is the dialer of the recipient only (senders keep w.n): its network can be cut as a whole, an
// anchor can answer nothing (the peer died without a word), or lose the acknowledgements.
type flaky struct {
	inner Dialer
	mu    sync.Mutex
	cut   bool
	hang  map[[32]byte]chan struct{} // a FETCH to the anchor blocks until the channel closes or ctx ends
	noAck map[[32]byte]bool          // ACK to the anchor fails: it died between the answer and the ACK
}

func newFlaky(inner Dialer) *flaky {
	return &flaky{inner: inner, hang: map[[32]byte]chan struct{}{}, noAck: map[[32]byte]bool{}}
}

func (f *flaky) Dial(ctx context.Context, device [32]byte) (Conn, error) {
	f.mu.Lock()
	cut, hang := f.cut, f.hang[device]
	f.mu.Unlock()
	if cut {
		return nil, errors.New("network is down")
	}
	c, err := f.inner.Dial(ctx, device)
	if err != nil {
		return nil, err
	}
	return &flakyConn{Conn: c, f: f, device: device, hang: hang}, nil
}

type flakyConn struct {
	Conn
	f      *flaky
	device [32]byte
	hang   chan struct{}
}

func (c *flakyConn) FetchMany(ctx context.Context, m FetchManyFrame) (Items, error) {
	if c.hang != nil {
		select {
		case <-c.hang:
			return Items{}, errors.New("anchor is gone")
		case <-ctx.Done():
			return Items{}, ctx.Err()
		}
	}
	return c.Conn.(ManyConn).FetchMany(ctx, m)
}

func (c *flakyConn) Ack(ctx context.Context, m Ack) error {
	c.f.mu.Lock()
	no := c.f.noAck[c.device]
	cut := c.f.cut
	c.f.mu.Unlock()
	if no || cut {
		return errors.New("anchor died before the acknowledgement")
	}
	return c.Conn.Ack(ctx, m)
}

// counts returns how many times each blob was offered to the handler.
func (r *recorder) counts() map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]int{}
	for _, b := range r.blobs {
		out[string(b)]++
	}
	return out
}

// An anchor dies after it gave a batch and before the ACK arrived. Nothing is lost: the other anchor
// still delivers, the first gives the batch again when it is back (the chat layer drops the repeat by
// its message ID), and what was acknowledged then is not given a third time.
func TestAnchorDyingBeforeTheAckLosesNothingAndRepeatsOnce(t *testing.T) {
	w, r, rec, _ := twoAnchors(t, nil)
	if err := r.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	fl := newFlaky(w.n)
	r.cfg.Dial = fl
	priv := r.Queues()
	w.deposit(t, priv[0], "A on the first anchor")
	w.deposit(t, priv[1], "B on the second anchor")

	fl.noAck[w.m.device] = true
	if err := r.Tick(context.Background()); err == nil {
		t.Fatal("the lost acknowledgement was not reported")
	}
	got := rec.counts()
	if got["A on the first anchor"] != 1 || got["B on the second anchor"] != 1 {
		t.Fatalf("after the failure: %v", got)
	}
	// the anchor is back
	fl.noAck[w.m.device] = false
	for i := 0; i < 3; i++ {
		if err := r.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	got = rec.counts()
	if got["A on the first anchor"] != 2 || got["B on the second anchor"] != 1 {
		t.Fatalf("A must come once more and then be acknowledged, B never again: %v", got)
	}
	if tot, _ := w.m.fx.srv.totalLocked(false); tot.Items != 0 {
		t.Fatalf("the first anchor still holds %d items", tot.Items)
	}
}

// An anchor that stops answering in the middle of a long poll (no error, no close) does not hold up the
// letters of the other anchor: they arrive within 5 s, and when the dead stream is dropped the first
// anchor is polled again and its letters arrive too.
func TestSilentAnchorMidPollSwitchesWithinFiveSeconds(t *testing.T) {
	w, r, rec, _ := twoAnchors(t, nil)
	if err := r.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	priv := r.Queues()
	fl := newFlaky(w.n)
	gone := make(chan struct{})
	fl.hang[w.m.device] = gone
	r.cfg.Dial = fl

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	time.Sleep(200 * time.Millisecond) // the poll on the first anchor is parked and will never answer
	start := time.Now()
	w.deposit(t, priv[1], "via the second")
	waitFor(t, "the second anchor delivers while the first is silent", func() bool { return rec.counts()["via the second"] == 1 })
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v", d)
	}

	// the dead stream breaks and the anchor is reachable again
	fl.mu.Lock()
	delete(fl.hang, w.m.device)
	fl.mu.Unlock()
	close(gone)
	w.deposit(t, priv[0], "via the first after it came back")
	waitFor(t, "the first anchor delivers after its stream was dropped", func() bool { return rec.counts()["via the first after it came back"] >= 1 })
}

// The network of the recipient is gone for 30 s, 5 min or 1 h: letters sent meanwhile all arrive after
// it returns, none twice, in the order they were put on the anchor.
func TestNetworkOutageThenEverythingArrivesOnceInOrder(t *testing.T) {
	for _, out := range []time.Duration{30 * time.Second, 5 * time.Minute, time.Hour} {
		t.Run(out.String(), func(t *testing.T) {
			w, r, rec, _ := twoAnchors(t, nil)
			if err := r.Tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			fl := newFlaky(w.n)
			r.cfg.Dial = fl
			priv := r.Queues()
			var mu sync.Mutex
			storedAt := map[string]int64{} // what the handler was told of each blob
			r.cfg.Handle = func(ctx context.Context, b []byte) bool {
				rec.add(b)
				if at, ok := StoredAt(ctx, b); ok {
					mu.Lock()
					storedAt[string(b)] = at.Unix()
					mu.Unlock()
				}
				return true
			}
			sent := map[string]int64{}
			put := func(q QueueRef, s string) {
				w.deposit(t, q, s)
				sent[s] = w.clock.Now().Unix()
			}
			put(priv[0], "before-0")
			w.clock.Advance(time.Second)
			fl.cut = true
			for i := 0; i < 3; i++ {
				put(priv[0], fmt.Sprint("m1-", i))
				w.clock.Advance(out / 6)
				put(priv[1], fmt.Sprint("m2-", i))
				if err := r.Tick(context.Background()); err == nil {
					t.Fatal("a cut network was not reported")
				}
				w.clock.Advance(out / 6)
			}
			if rec.count() != 0 {
				t.Fatalf("%d letters during the outage", rec.count())
			}
			fl.cut = false
			for i := 0; i < 3; i++ {
				if err := r.Tick(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			counts := rec.counts()
			if len(counts) != 7 {
				t.Fatalf("%d of 7 letters: %v", len(counts), counts)
			}
			for k, n := range counts {
				if n != 1 {
					t.Fatalf("%q offered %d times", k, n)
				}
			}
			// the anchor does not hand letters over in the order they came (item IDs are random), so the
			// chat orders them by the time the anchor laid each down: that must be the true time, however late
			// the letter is fetched
			for k, want := range sent {
				if got := storedAt[k]; got != want {
					t.Fatalf("%q: stored at %d, sent at %d", k, got, want)
				}
			}
		})
	}
}
