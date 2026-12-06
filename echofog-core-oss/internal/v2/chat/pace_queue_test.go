package chat

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/frame"
)

// The DELIVERs to a device are counted in one pace, whatever they carry, and those that wait are served by class: a
// letter of a person is not held back by the catch-up of a space. What waits is bounded, and a refusal is told.

type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []fakeTimer
}

type fakeTimer struct {
	at time.Time
	ch chan time.Time
}

func newFakeClock() *fakeClock { return &fakeClock{now: time.Unix(1_800_000_000, 0)} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	c.timers = append(c.timers, fakeTimer{c.now.Add(d), ch})
	return ch
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	keep := c.timers[:0]
	for _, t := range c.timers {
		if !t.at.After(c.now) {
			t.ch <- c.now
		} else {
			keep = append(keep, t)
		}
	}
	c.timers = keep
}

// counting is a link to a device that takes every letter, safe for many at once, and how many streams were opened.
func counting(t *testing.T) (*StreamLink, *atomic.Int64) {
	var opened atomic.Int64
	l := &StreamLink{Open: func(context.Context, [32]byte) (Stream, error) {
		opened.Add(1)
		rs := &replyStream{fakeStream: newStream()}
		rs.reply = func(req uint64) []frame.Frame { return []frame.Frame{delivered(t, req, chatpb.StatusOK)} }
		return rs, nil
	}}
	return l, &opened
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 2000 {
		if ok() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("never: %s", what)
}

// 1000 pages of a catch-up and one letter of a person: the letter goes in the next second, and no more wait than the
// bound, the rest are refused at once and told so.
func TestALetterOfAPersonGoesAheadOfAThousandPages(t *testing.T) {
	t.Parallel()
	l, _ := counting(t)
	clk := newFakeClock()
	l.Now, l.PaceAfter = clk.Now, clk.After
	var sent, refused, other atomic.Int64
	var wg sync.WaitGroup
	for range 1000 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := l.Deliver(withClass(context.Background(), classBulk), [32]byte{1}, []byte("page"))
			switch {
			case err == nil:
				sent.Add(1)
			case errors.Is(err, ErrPaceFull):
				refused.Add(1)
			default:
				other.Add(1)
			}
		}()
	}
	until(t, "the pages wait or are refused", func() bool {
		return sent.Load()+refused.Load() == int64(1000-paceWaitersDevice) && l.pace.waitingFor([32]byte{1}) == paceWaitersDevice
	})
	if sent.Load() != paceDelivers {
		t.Fatalf("%d pages went at once, the pace is %d", sent.Load(), paceDelivers)
	}
	var human atomic.Bool
	go func() {
		if st, err := l.Deliver(context.Background(), [32]byte{1}, []byte("hi")); err == nil && st == chatpb.StatusOK {
			human.Store(true)
		}
	}()
	until(t, "the letter waits", func() bool { return l.pace.waitingFor([32]byte{1}) == paceWaitersDevice+1 })
	clk.Advance(time.Second)
	until(t, "the letter goes within a second", human.Load)
	// it went before the pages that had been waiting: of the turns of the second, the pages have the rest
	until(t, "the pages follow", func() bool { return sent.Load() == 2*paceDelivers-1 })
	if other.Load() != 0 {
		t.Fatalf("%d DELIVERs failed otherwise", other.Load())
	}
	if refused.Load() != int64(1000-paceDelivers-paceWaitersDevice) {
		t.Fatalf("%d refused", refused.Load())
	}
	// let the rest go
	for range 40 {
		clk.Advance(time.Second)
		time.Sleep(5 * time.Millisecond)
	}
	wg.Wait()
}

// A spam of what goes ahead of the pace is cut by the rate of the session.
func TestWhatGoesAheadIsBoundedByTheRateOfTheSession(t *testing.T) {
	t.Parallel()
	l, opened := counting(t)
	clk := newFakeClock()
	l.Now, l.PaceAfter = clk.Now, clk.After
	ctx := urgent(context.Background())
	for range 3 * DeliverRate {
		go func() { _, _ = l.Deliver(ctx, [32]byte{2}, []byte("w")) }()
	}
	until(t, "the session rate is reached", func() bool { return opened.Load() >= DeliverRate })
	time.Sleep(50 * time.Millisecond)
	if n := opened.Load(); n != DeliverRate {
		t.Fatalf("%d went in a second, the session takes %d", n, DeliverRate)
	}
	clk.Advance(time.Second)
	until(t, "the next second", func() bool { return opened.Load() == 2*DeliverRate })
	clk.Advance(time.Second)
	until(t, "the third", func() bool { return opened.Load() == 3*DeliverRate })
}

// A forward, an album or a voice message is a letter of a person: it is counted in the pace. Only a call and the word
// of a window go ahead.
func TestAForwardIsNotSentAsUrgent(t *testing.T) {
	w, a, b, l := racing(t)
	established(t, w, a, b, l)
	before := l.urgentSends()
	if _, err := a.svc.Send(context.Background(), b.self.Node, &chatpb.PersonalMessageProto{Timestamp: 1_800_000_000, Metadata: "forward:{}"}); err != nil {
		t.Fatal(err)
	}
	w.pass(a, 10*time.Second)
	a.svc.Wait()
	if n := l.urgentSends() - before; n != 0 {
		t.Fatalf("%d urgent sends of a forward", n)
	}
}

// Catch-up of a space is at most half of the outbox: the letters of a person always have room, and when there is
// none the sender is told, never a letter lost without a word.
func TestCatchUpDoesNotCrowdOutLetters(t *testing.T) {
	w := newWorld(t)
	w.tune = func(c *ServiceConfig) { c.MaxOutbox, c.MaxOutboxPerPeer = 8, 8 }
	a, b := w.newPeer(), w.newPeer()
	w.down[b.self.Device] = true
	w.mailDown = true
	var pages int
	for range 20 {
		if _, err := a.svc.SendSpace(context.Background(), b.self.Node, text("page")); err != nil {
			if !errors.Is(err, ErrOutboxFull) {
				t.Fatal(err)
			}
			break
		}
		pages++
	}
	if pages != 4 {
		t.Fatalf("%d pages taken, half of 8 is 4", pages)
	}
	ids := map[[16]byte]bool{}
	for i := range 4 {
		id, err := a.svc.Send(context.Background(), b.self.Node, text("hi"))
		if err != nil {
			t.Fatalf("letter %d: %v", i, err)
		}
		ids[id] = true
	}
	for id := range ids {
		if _, ok := a.svc.Status(id); !ok {
			t.Fatal("a letter taken and not kept")
		}
	}
	if _, err := a.svc.Send(context.Background(), b.self.Node, text("hi")); !errors.Is(err, ErrOutboxFull) {
		t.Fatalf("the ninth: %v", err)
	}
	if st := a.svc.Stats(); st.Outbox != 8 {
		t.Fatalf("counters %+v", st)
	}
}
