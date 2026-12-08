package mailbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"testing"
	"time"
)

func (c *directConn) FetchMany(ctx context.Context, m FetchManyFrame) (Items, error) {
	c.mu.Lock()
	c.waits = append(c.waits, m.Wait)
	c.many = append(c.many, len(m.Queues))
	c.mu.Unlock()
	return c.srv.FetchMany(ctx, c.peer, m)
}

func parked(s *Server) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.waiterNum
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never: " + what)
		}
	}
}

func TestAnchorLimits(t *testing.T) {
	l := AnchorLimits()
	if l.PrivateItems != 2000 || l.PrivateBytes != 20<<20 || l.PublicItems != 100 || l.PublicBytes != 2<<20 ||
		l.MaxWaiters != 50000 || l.QueuesPerNode != 256 || l.ItemTTL != 14*24*time.Hour || l.DedupeTTL != 14*24*time.Hour {
		t.Fatalf("%+v", l)
	}
	if d := DefaultLimits(); d.MaxWaiters != 256 || d.MaxWaitersPerKey != 8 || d.QueuesPerNode != 64 || d.ItemTTL != 7*24*time.Hour {
		t.Fatalf("%+v", d)
	}
}

func TestMaxWaitersComesFromTheLimits(t *testing.T) {
	f := newFixture(t, func(c *Config) { c.Limits = &Limits{MaxWaiters: 2, MaxWaitersPerKey: 1} })
	if _, ok := f.srv.addWaiter("a"); !ok {
		t.Fatal("the first waiter")
	}
	if _, ok := f.srv.addWaiter("a"); ok {
		t.Fatal("a second waiter on one queue above MaxWaitersPerKey")
	}
	if _, ok := f.srv.addWaiter("b"); !ok {
		t.Fatal("the second waiter")
	}
	if _, ok := f.srv.addWaiter("c"); ok {
		t.Fatal("a third waiter above MaxWaiters")
	}
}

func TestAKnownAnchorHasFiftyTimesTheQuota(t *testing.T) {
	var known [32]byte
	f := newFixture(t, func(c *Config) {
		c.Limits = &Limits{QuotaItemsPerDay: 2}
		c.IsKnownAnchor = func(n [32]byte) bool { return n == known }
	})
	owner := f.peer(1)
	f.create(t, owner, 0, false, 0)
	deposit := func(node byte, i int) uint32 {
		p := f.peer(node)
		p.Node, p.Remote = [32]byte{node}, netip.AddrPort{} // no diversity unit: the quota of the node alone
		st, _, err := f.srv.Deposit(p, Deposit{Req: 1, Queue: f.queue, Blob: []byte(fmt.Sprint(node, i))})
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	known = [32]byte{7}
	for i := range 100 {
		if st := deposit(7, i); st != StatusStored {
			t.Fatalf("deposit %d of a listed anchor: %d", i, st)
		}
	}
	if st := deposit(7, 100); st == StatusStored {
		t.Fatal("a listed anchor above fifty times the quota")
	}
	deposit(8, 0)
	deposit(8, 1)
	if st := deposit(8, 2); st == StatusStored {
		t.Fatal("another node above the quota")
	}
}

func TestNewSessionsAreAdmittedAtALimitedRate(t *testing.T) {
	clock := newTestClock()
	m := newRelay(t, clock, func(c *Config) { c.Limits = &Limits{NewSessionsPerSecond: 2} })
	f := m.fx
	f.create(t, f.peer(1), 0, false, 0)
	fetch := func(sid byte) error {
		p := f.peer(1)
		p.SID = [16]byte{sid, 9}
		_, _, err := f.srv.Fetch(context.Background(), p, Fetch{Req: 2, Queue: f.queue, Auth: signFor(t, f.signer, OpFetch, p.SID, f.queue, 2)})
		return err
	}
	clock.Advance(time.Minute)
	var refused int
	for sid := range byte(10) {
		if err := fetch(sid); errors.Is(err, ErrRefused) {
			refused++
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if refused < 5 {
		t.Fatalf("%d of 10 new sessions at once were refused at 2 a second", refused)
	}
	if err := fetch(0); err != nil {
		t.Fatalf("a session already admitted: %v", err)
	}
	clock.Advance(time.Second)
	if err := fetch(200); err != nil {
		t.Fatalf("a new session a second later: %v", err)
	}
}

// twenty queues of one recipient, one parked long-poll, woken by a deposit in any of them
func TestOneLongPollOverTwentyQueuesWakesFromAny(t *testing.T) {
	f := newFixture(t, nil)
	p := f.peer(1)
	var queues [][]byte
	m := FetchManyFrame{Req: 5, Max: 10, Wait: 30}
	for i := range 20 {
		f.queue = bytes.Repeat([]byte{byte(i + 1)}, QueueSize)
		f.create(t, p, 0, false, 0)
		q := f.queue
		queues = append(queues, q)
		m.Queues = append(m.Queues, QueueProof{Queue: q, Auth: signFor(t, f.signer, OpFetch, p.SID, q, 5)})
	}
	type answer struct {
		items []Item
		err   error
	}
	got := make(chan answer, 1)
	go func() {
		out, err := f.srv.FetchMany(context.Background(), p, m)
		got <- answer{out.Items, err}
	}()
	waitFor(t, "the long-poll parks", func() bool { return parked(f.srv) > 0 })
	if n := parked(f.srv); n != 1 {
		t.Fatalf("%d waiters for one client", n)
	}
	if st, _, err := f.srv.Deposit(p, Deposit{Req: 1, Queue: queues[13], Blob: []byte("hello")}); err != nil || st != StatusStored {
		t.Fatal(st, err)
	}
	select {
	case a := <-got:
		if a.err != nil || len(a.items) != 1 || string(a.items[0].Blob) != "hello" || string(a.items[0].Queue) != string(queues[13]) {
			t.Fatalf("%+v %v", a.items, a.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the deposit did not wake the long-poll")
	}
	if n := parked(f.srv); n != 0 {
		t.Fatalf("%d waiters left", n)
	}
}

// A queue the relay does not serve is named, whether it is gone or the proof is wrong, and the answer
// does not wait; the other queues are served.
func TestFetchManyNamesTheQueuesItDoesNotServe(t *testing.T) {
	f := newFixture(t, nil)
	p := f.peer(1)
	f.create(t, p, 0, false, 0)
	q := f.queue
	gone := bytes.Repeat([]byte{7}, QueueSize)
	m := FetchManyFrame{Req: 5, Wait: 30, Queues: []QueueProof{
		{Queue: gone, Auth: signFor(t, f.signer, OpFetch, p.SID, gone, 5)},
		{Queue: q, Auth: signFor(t, f.signer, OpFetch, p.SID, q, 5)},
	}}
	out, err := f.srv.FetchMany(context.Background(), p, m)
	if err != nil || len(out.Items) != 0 || len(out.Unknown) != 1 || !bytes.Equal(out.Unknown[0], gone) {
		t.Fatalf("%+v %v", out, err)
	}
	if _, _, err := f.srv.Deposit(p, Deposit{Req: 1, Queue: q, Blob: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	if out, err = f.srv.FetchMany(context.Background(), p, m); err != nil || len(out.Items) != 1 {
		t.Fatalf("%+v %v", out, err)
	}
	m.Queues[1].Auth = signFor(t, f.signer, OpFetch, p.SID, q, 6)
	if out, err = f.srv.FetchMany(context.Background(), p, m); err != nil || len(out.Items) != 0 || len(out.Unknown) != 2 {
		t.Fatalf("a bad proof: %+v %v", out, err)
	}
}

// An anchor that lost a queue says so, and the recipient makes a new one.
func TestReceiverMakesAQueueTheAnchorLostAnew(t *testing.T) {
	w, r, rec, anchors := twoAnchors(t, nil)
	*anchors = [][32]byte{w.m.device}
	_ = r.Tick(context.Background())
	lost := r.Queues()[0]
	if err := w.m.fx.srv.cfg.Store.Delete(queueKey(lost.Queue[:])); err != nil {
		t.Fatal(err)
	}
	_ = r.Tick(context.Background()) // the anchor names it
	_ = r.Tick(context.Background())
	now := r.Queues()
	if len(now) != 1 || now[0].Queue == lost.Queue {
		t.Fatalf("%v", now)
	}
	w.deposit(t, now[0], "to the new queue")
	_ = r.Tick(context.Background())
	if rec.count() != 1 {
		t.Fatal("the new queue is not read")
	}
}

// ---- the recipient with two anchors ------------------------------------------------------------

func twoAnchors(t *testing.T, handle func([]byte) bool) (*world, *Receiver, *recorder, *[][32]byte) {
	t.Helper()
	w := newWorld(t)
	w.f.fx.srv.cfg.SelfDevice = w.f.device
	anchors := &[][32]byte{w.m.device, w.f.device}
	r, rec := w.receiverWith(t, handle, nil, func() [][32]byte { return *anchors })
	return w, r, rec, anchors
}

// deposit puts blob in the queue q through the other relay, or through q's own.
func (w *world) deposit(t *testing.T, q QueueRef, blob string) {
	t.Helper()
	m := w.m
	if q.Relay == w.f.device {
		m = w.f
	}
	s := &Sender{Dial: w.n}
	st, err := s.Deposit(context.Background(), q.Relay, Target{Relay: q.Relay, HS: m.fx.hs.Public().Key(), Queue: q.Queue[:]}, []byte(blob))
	if err != nil || st != StatusStored {
		t.Fatalf("deposit %q: %d %v", blob, st, err)
	}
}

func TestOneAnchorDownTheOtherStillDelivers(t *testing.T) {
	w, r, rec, _ := twoAnchors(t, nil)
	if err := r.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	private, recovery := r.Queues(), r.Current(RoleRecovery, "")
	if len(private) != 2 || len(recovery) != 2 || private[0].Relay != w.m.device || private[1].Relay != w.f.device {
		t.Fatalf("private %v, recovery %v", private, recovery)
	}
	// one logical queue has one ID on both anchors (services.md 4.2.1)
	if private[0].Queue != private[1].Queue || recovery[0].Queue != recovery[1].Queue || private[0].Queue == recovery[0].Queue {
		t.Fatalf("private %x %x, recovery %x %x", private[0].Queue, private[1].Queue, recovery[0].Queue, recovery[1].Queue)
	}
	w.n.failing[w.m.device] = true
	w.deposit(t, private[1], "by the second anchor")
	w.deposit(t, recovery[1], "and its recovery queue")
	if err := r.Tick(context.Background()); err == nil {
		t.Fatal("the dead anchor was not reported")
	}
	if rec.count() != 2 {
		t.Fatalf("%d messages from the live anchor", rec.count())
	}
	for _, c := range w.n.conns {
		for _, n := range c.many {
			if n != 2 {
				t.Fatalf("a FETCH_MANY of %d queues, want both queues of the anchor in one", n)
			}
		}
	}
}

func TestPrivateRotationAnnouncesAndRecoveryKeepsSixteenDays(t *testing.T) {
	w, r, rec, _ := twoAnchors(t, nil)
	_ = r.Tick(context.Background())
	private, recovery := r.Queues()[0], r.Current(RoleRecovery, "")[0]
	before := len(rec.announce_)
	w.clock.Advance(29 * time.Hour)
	_ = r.Tick(context.Background())
	if r.Queues()[0].Queue == private.Queue || r.Current(RoleRecovery, "")[0].Queue != recovery.Queue {
		t.Fatal("29 hours: the private queue rotates, the recovery queue does not")
	}
	var told int
	for _, q := range rec.announce_[before:] {
		if q.Role != RolePrivate {
			t.Fatalf("announced %v", q.Role)
		}
		told++
	}
	if told != 2 {
		t.Fatalf("%d new private queues announced, want one for each anchor", told)
	}
	w.deposit(t, private, "to the old queue")
	_ = r.Tick(context.Background())
	if rec.count() != 1 {
		t.Fatal("the old private queue is not read")
	}
	w.clock.Advance(13 * 24 * time.Hour) // the recovery queue has less than 16 days left
	_ = r.Tick(context.Background())
	next := r.Current(RoleRecovery, "")[0]
	if next.Queue == recovery.Queue || next.Expires.Sub(w.clock.Now()) < 29*24*time.Hour {
		t.Fatalf("no new recovery queue: %v", next)
	}
	w.deposit(t, recovery, "to the old recovery queue")
	_ = r.Tick(context.Background())
	if rec.count() != 2 {
		t.Fatal("the old recovery queue is not read to its end")
	}
}

func TestAReplacedAnchorIsReadForSevenDays(t *testing.T) {
	w, r, rec, anchors := twoAnchors(t, nil)
	*anchors = [][32]byte{w.m.device}
	_ = r.Tick(context.Background())
	old := r.Queues()[0]
	*anchors = [][32]byte{w.f.device}
	_ = r.Tick(context.Background())
	if q := r.Queues(); len(q) != 1 || q[0].Relay != w.f.device {
		t.Fatalf("%v", q)
	}
	w.clock.Advance(6 * 24 * time.Hour)
	w.deposit(t, old, "to the former anchor")
	_ = r.Tick(context.Background())
	if rec.count() != 1 {
		t.Fatal("the former anchor is not read")
	}
	w.clock.Advance(2 * 24 * time.Hour)
	dials := func() (n int) {
		for _, c := range w.n.conns {
			if c.srv == w.m.fx.srv {
				n++
			}
		}
		return n
	}
	before := dials()
	_ = r.Tick(context.Background())
	if dials() != before {
		t.Fatal("the former anchor is still called after 7 days")
	}
}

func TestLinkAndSpaceQueues(t *testing.T) {
	w, r, rec, _ := twoAnchors(t, nil)
	if err := r.Open(Slot{Role: RoleLink, Name: "l1", Public: true, PowBits: 1, Until: w.clock.Now().Add(3 * 24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := r.Open(Slot{Role: RoleSpace, Name: "s1"}); err != nil {
		t.Fatal(err)
	}
	_ = r.Tick(context.Background())
	link, space := r.Current(RoleLink, "l1"), r.Current(RoleSpace, "s1")
	if len(link) != 2 || len(space) != 2 || link[0].Name != "l1" {
		t.Fatalf("link %v space %v", link, space)
	}
	if err := r.Rotate(RoleSpace, "s1"); err != nil {
		t.Fatal(err)
	}
	_ = r.Tick(context.Background())
	if r.Current(RoleSpace, "s1")[0].Queue == space[0].Queue {
		t.Fatal("the space queue did not rotate on command")
	}
	w.deposit(t, space[0], "old space queue")
	_ = r.Tick(context.Background())
	if rec.count() != 1 {
		t.Fatal("the old space queue is not read")
	}
	if err := r.CloseSlot(RoleLink, "l1"); err != nil {
		t.Fatal(err)
	}
	if len(r.Current(RoleLink, "l1")) != 0 {
		t.Fatal("a closed link keeps its queue")
	}
	_ = r.Tick(context.Background())
	last := w.n.conns[len(w.n.conns)-1]
	if n := last.many[len(last.many)-1]; n != 4 { // private, recovery, space and the old space queue
		t.Fatalf("%d queues polled after the link was closed", n)
	}
}

// Run keeps one long poll per anchor: a deposit is fetched while it waits.
func TestRunFetchesWhileItWaits(t *testing.T) {
	w := newWorld(t)
	m := w.m.fx.srv
	m.now, m.aft = time.Now, time.After
	got := make(chan string, 4)
	r, _ := w.receiverWith(t, func(b []byte) bool { got <- string(b); return true }, nil, func() [][32]byte { return [][32]byte{w.m.device} })
	r.cfg.Now, r.cfg.Wait = time.Now, 30*time.Second
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.Run(ctx) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("Run did not end")
		}
	}()
	waitFor(t, "the long-poll parks", func() bool { return parked(m) == 1 })
	w.deposit(t, r.Queues()[0], "while waiting")
	select {
	case s := <-got:
		if s != "while waiting" {
			t.Fatal(s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("not fetched")
	}
	// a queue made during the poll is read at once, not after it
	if err := r.Open(Slot{Role: RoleSpace, Name: "s"}); err != nil {
		t.Fatal(err)
	}
	r.Wake()
	waitFor(t, "the space queue", func() bool { return len(r.Current(RoleSpace, "s")) == 1 })
	w.deposit(t, r.Current(RoleSpace, "s")[0], "in the new queue")
	select {
	case s := <-got:
		if s != "in the new queue" {
			t.Fatal(s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the new queue is not read while the old poll waits")
	}
}

func TestReconnectPauses(t *testing.T) {
	for i, base := range []time.Duration{1, 2, 4, 8, 23, 23, 23} {
		base *= time.Second
		for range 200 {
			if p := reconnectPause(i); p < base*7/10 || p > min(base*13/10, 30*time.Second) {
				t.Fatalf("attempt %d: %v", i, p)
			}
		}
	}
}

// An anchor that comes back after its records here were forgotten still holds the queue of the slot.
func TestAReturningAnchorKeepsTheQueueItHolds(t *testing.T) {
	w, r, rec, anchors := twoAnchors(t, nil)
	_ = r.Tick(context.Background())
	*anchors = [][32]byte{w.f.device}
	_ = r.Tick(context.Background())
	w.clock.Advance(8 * 24 * time.Hour) // the records of the former anchor are gone; its recovery queue lives
	_ = r.Tick(context.Background())
	*anchors = [][32]byte{w.f.device, w.m.device}
	_ = r.Tick(context.Background())
	q := r.Current(RoleRecovery, "")
	if len(q) != 2 || q[0].Queue != q[1].Queue {
		t.Fatalf("%v", q)
	}
	w.deposit(t, q[1], "to the anchor that came back")
	_ = r.Tick(context.Background())
	if rec.count() != 1 {
		t.Fatal("not read")
	}
}
