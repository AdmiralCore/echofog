package chat

import (
	"context"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// hangDir is a directory whose lookup does not end, and that knows some accounts without it.
type hangDir struct {
	known map[[32]byte]*peer
	stop  chan struct{}
}

func (d *hangDir) Resolve(ctx context.Context, _ [32]byte) (*dht.Resolved, error) {
	select {
	case <-d.stop:
	case <-ctx.Done():
	}
	return nil, errNoData
}

func (d *hangDir) Known(_ context.Context, account [32]byte) (*dht.Resolved, error) {
	p := d.known[account]
	if p == nil {
		return nil, errNoData
	}
	return &dht.Resolved{Devices: p.dl, Prekeys: []*objects.Prekeys{p.prekeys()}}, nil
}

// crowd is the link to many accounts behind two devices: one answers, the other says nothing.
type crowd struct {
	silent [32]byte
	took   atomic.Int32
	calls  atomic.Int32
}

func (c *crowd) DeliverOpen(ctx context.Context, device [32]byte, _ []byte) (uint32, error) {
	if device == c.silent {
		<-ctx.Done()
		return 0, ctx.Err()
	}
	c.took.Add(1)
	return chatpb.StatusOK, nil
}

func (c *crowd) Deliver(context.Context, [32]byte, []byte) (uint32, error) {
	c.calls.Add(1)
	return 0, ErrNoAnswer
}

// An event of a space goes over the sessions there are at once: a directory that does not answer
// and members who say nothing hold nobody else back.
func TestAnEventOfASpaceDoesNotWaitForTheDirectoryOrTheSilent(t *testing.T) {
	w := newWorld(t)
	loud, quiet := w.newPeer(), w.newPeer()
	dir := &hangDir{known: map[[32]byte]*peer{}, stop: make(chan struct{})}
	link := &crowd{silent: quiet.self.Device}
	w.tune = func(c *ServiceConfig) { c.Dir, c.Link, c.Mail = dir, link, nil }
	a := w.newPeer()
	var to [][32]byte
	for i := 0; i < 50; i++ {
		id := [32]byte{0xee, byte(i)}
		p := loud
		if i%5 == 0 {
			p = quiet
		}
		dir.known[id] = p
		to = append(to, id)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); close(dir.stop); a.svc.Wait() })
	for _, id := range to {
		if _, err := a.svc.SendSpace(ctx, id, &chatpb.PersonalMessageProto{ConvEvent: []byte("event")}); err != nil {
			t.Fatal(err)
		}
	}
	end := time.After(time.Second)
	for link.took.Load() < 40 {
		a.svc.Dispatch(ctx)
		select {
		case <-a.svc.Woken():
		case <-time.After(10 * time.Millisecond):
		case <-end:
			t.Fatalf("%d of 40 have the event after a second", link.took.Load())
		}
	}
	if n := link.calls.Load(); n != 0 {
		t.Fatalf("%d calls were made", n)
	}
}

// Without a session the event takes the ordinary way.
func TestAnEventOfASpaceWithoutASessionTakesTheOrdinaryWay(t *testing.T) {
	w := newWorld(t)
	link := &ways{open: map[[32]byte]bool{}}
	b := w.newPeer()
	w.tune = func(c *ServiceConfig) { link.linkFake = linkFake{w: w}; c.Link = link }
	a := w.newPeer()
	link.from = a
	id, err := a.svc.SendSpace(context.Background(), b.self.Node, &chatpb.PersonalMessageProto{ConvEvent: []byte("event")})
	if err != nil {
		t.Fatal(err)
	}
	w.tick(a)
	w.tick(a)
	a.svc.Wait()
	if st, _ := a.svc.Status(id); st != StateDelivered && st != StateMailbox {
		t.Fatalf("state %v", st)
	}
}

// A silent session is waited for SpaceWait, then the letter goes on the ordinary way.
func TestASilentSessionLeavesTheEventToTheOrdinaryWay(t *testing.T) {
	w := newWorld(t)
	link := &ways{open: map[[32]byte]bool{}, hang: map[[32]byte]chan struct{}{}}
	b := w.newPeer()
	w.tune = func(c *ServiceConfig) { link.linkFake = linkFake{w: w}; c.Link = link }
	a := w.newPeer()
	link.from = a
	link.open[b.self.Device], link.hang[b.self.Device] = true, make(chan struct{})
	id, err := a.svc.SendSpace(context.Background(), b.self.Node, &chatpb.PersonalMessageProto{ConvEvent: []byte("event")})
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	w.tick(a)
	if d := time.Since(began); d < SpaceWait-100*time.Millisecond || d > SpaceWait+2*time.Second {
		t.Fatalf("the silent session was waited for %v", d)
	}
	link.mu.Lock()
	link.open[b.self.Device] = false
	link.mu.Unlock()
	w.clock.Add(time.Minute)
	w.tick(a)
	a.svc.Wait()
	if st, _ := a.svc.Status(id); st != StateDelivered && st != StateMailbox {
		t.Fatalf("state %v", st)
	}
}

// Known answers from what is kept and from the device over its session, and never asks the DHT.
func TestKnownNeverAsksTheDHT(t *testing.T) {
	e := newKenv(t)
	a, b, c := e.w.newPeer(), e.w.newPeer(), e.w.newPeer()
	e.know(a, b)
	e.live[b.self.Device] = true
	if res, err := e.dirFor(a.self.Node).Known(context.Background(), b.self.Node); err != nil || pickPrekeys(res) == nil {
		t.Fatalf("a member with a session: %v", err)
	}
	if _, err := e.dirFor(a.self.Node).Known(context.Background(), c.self.Node); err == nil {
		t.Fatal("an unknown account was answered")
	}
	e.dirFor(a.self.Node).wait()
	if n, _ := e.calls(); n != 0 {
		t.Fatalf("the DHT was asked %d times", n)
	}
}

// News of a space has workers of its own: letters of people that hold all of theirs do not hold
// it back.
func TestNewsOfASpaceHasWorkersOfItsOwn(t *testing.T) {
	w := newWorld(t)
	loud, quiet := w.newPeer(), w.newPeer()
	dir := &hangDir{known: map[[32]byte]*peer{}, stop: make(chan struct{})}
	link := &crowd{silent: quiet.self.Device}
	w.tune = func(c *ServiceConfig) { c.Dir, c.Link, c.Mail = dir, link, nil }
	a := w.newPeer()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); close(dir.stop); a.svc.Wait() })
	for i := 0; i < passWorkers+4; i++ {
		if _, err := a.svc.Send(ctx, [32]byte{0xdd, byte(i)}, text("to somebody far")); err != nil {
			t.Fatal(err)
		}
	}
	a.svc.Dispatch(ctx)
	if n := len(a.svc.places); n != passWorkers {
		t.Fatalf("%d of %d workers of letters are held", n, passWorkers)
	}
	here := [32]byte{0xee}
	dir.known[here] = loud
	if _, err := a.svc.SendSpace(ctx, here, &chatpb.PersonalMessageProto{ConvEvent: []byte("event")}); err != nil {
		t.Fatal(err)
	}
	a.svc.Dispatch(ctx)
	for end := time.Now().Add(time.Second); link.took.Load() == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the news waited for the letters")
		}
	}
}

// A page of a comparison that is answered after SpaceWait is not taken for silence: its answer is
// waited for, and the bytes do not go again.
func TestAPageAnsweredSlowlyIsNotSentAgain(t *testing.T) {
	w := newWorld(t)
	link := &ways{open: map[[32]byte]bool{}, hang: map[[32]byte]chan struct{}{}}
	b := w.newPeer()
	w.tune = func(c *ServiceConfig) { link.linkFake = linkFake{w: w}; c.Link = link }
	a := w.newPeer()
	link.from = a
	answer := make(chan struct{})
	link.open[b.self.Device], link.hang[b.self.Device] = true, answer
	id, err := a.svc.SendSpace(context.Background(), b.self.Node, &chatpb.PersonalMessageProto{ConvSync: []byte("page")})
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	w.tick(a)
	if d := time.Since(began); d > SpaceWait+2*time.Second {
		t.Fatalf("the worker was held for %v", d)
	}
	w.clock.Add(5 * time.Second)
	w.tick(a)
	if opened, calls := link.counts(); opened != 1 || calls != 0 {
		t.Fatalf("while the answer is waited for: %d sends, %d calls", opened, calls)
	}
	close(answer)
	a.svc.Wait()
	if st, _ := a.svc.Status(id); st != StateDelivered {
		t.Fatalf("state %v", st)
	}
	if opened, _ := link.counts(); opened != 1 {
		t.Fatalf("%d sends", opened)
	}
}

// The journal says "sent" over a session only when there is one.
func TestNoSentLineWithoutASession(t *testing.T) {
	w := newWorld(t)
	out := &lines{}
	link := &ways{open: map[[32]byte]bool{}}
	b := w.newPeer()
	w.tune = func(c *ServiceConfig) {
		link.linkFake = linkFake{w: w}
		c.Link, c.Log = link, slog.New(slog.NewTextHandler(out, nil))
	}
	a := w.newPeer()
	link.from = a
	if _, err := a.svc.SendSpace(context.Background(), b.self.Node, &chatpb.PersonalMessageProto{ConvEvent: []byte("event")}); err != nil {
		t.Fatal(err)
	}
	a.svc.serveSpace(context.Background(), b.self.Node)
	if got := out.String(); !strings.Contains(got, "state=queued") || strings.Contains(got, "state=sent") {
		t.Fatalf("journal:\n%s", got)
	}
}

// A session that is silent after a page the worker left is not written to again in that pass: the
// rest takes the ordinary way.
func TestAfterAPageLeftTheRestTakesTheOrdinaryWay(t *testing.T) {
	w := newWorld(t)
	link := &ways{open: map[[32]byte]bool{}, hang: map[[32]byte]chan struct{}{}}
	b := w.newPeer()
	w.tune = func(c *ServiceConfig) { link.linkFake = linkFake{w: w}; c.Link = link }
	a := w.newPeer()
	link.from = a
	link.open[b.self.Device] = true
	if _, err := a.svc.SendSpace(context.Background(), b.self.Node, &chatpb.PersonalMessageProto{ConvEvent: []byte("hello")}); err != nil {
		t.Fatal(err)
	}
	w.tick(a) // the chat session is started
	a.svc.Wait()
	silent := make(chan struct{})
	link.mu.Lock()
	link.hang[b.self.Device], link.opened = silent, 0
	link.mu.Unlock()
	var ids [][16]byte
	for i := 0; i < 6; i++ {
		m := &chatpb.PersonalMessageProto{ConvSync: []byte("page")}
		if i == 5 {
			m = &chatpb.PersonalMessageProto{ConvEvent: []byte("event")}
		}
		id, err := a.svc.SendSpace(context.Background(), b.self.Node, m)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	began := time.Now()
	a.svc.serveSpace(context.Background(), b.self.Node)
	if d := time.Since(began); d > SpaceWait+2*time.Second {
		t.Fatalf("the worker was held for %v", d)
	}
	if opened, _ := link.counts(); opened != 1 {
		t.Fatalf("%d sends over the silent session", opened)
	}
	// nor in a later pass, while the session is still there and still says nothing
	a.svc.serveSpace(context.Background(), b.self.Node)
	if opened, _ := link.counts(); opened != 1 {
		t.Fatalf("%d sends over the silent session after the next short pass", opened)
	}
	link.mu.Lock()
	link.open[b.self.Device] = false
	link.mu.Unlock()
	w.tick(a)
	close(silent)
	a.svc.Wait()
	for i, id := range ids {
		if st, _ := a.svc.Status(id); st != StateDelivered && st != StateMailbox {
			t.Fatalf("item %d: state %v", i, st)
		}
	}
}
