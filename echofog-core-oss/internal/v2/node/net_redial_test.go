package node_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/service"
)

// redialRig is a client a and a server b with a chat service, joined by in-memory carriers pushed by hand.
type redialRig struct {
	a, b *testNode
	qb   *carrierQueue
	ctx  context.Context
}

func newRedialRig(t *testing.T, gap time.Duration) *redialRig {
	t.Helper()
	qb := newCarrierQueue()
	b := newTestNodeWith(t, cards.Visible, true, []carrier.Listener{qb}, nil, func(c *node.Config) { c.Chat = true })
	a := newTestNodeWith(t, cards.Visible, false, nil, nil, func(c *node.Config) { c.Chat, c.RedialGap = true, gap })
	b.start(t)
	a.start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	return &redialRig{a: a, b: b, qb: qb, ctx: ctx}
}

// connect opens a session a to b on a fresh carrier pair and returns the pair.
func (g *redialRig) connect(t *testing.T) (*memcarrier.Pair, *mux.Session) {
	t.Helper()
	p := memcarrier.NewQUIC()
	g.qb.push(p.Server)
	_, s, err := g.a.rt.Session(g.ctx, g.b.id.DeviceID, node.DialOpt{Card: g.b.peerCard(t), Carrier: p.Client})
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	return p, s
}

// loseEveryPath ends the carrier of the session and waits until the session has no path left but is still in the table.
func (g *redialRig) loseEveryPath(t *testing.T, p *memcarrier.Pair, s *mux.Session) {
	t.Helper()
	_ = p.Client.Close()
	waitFor(t, 10*time.Second, "the session has lost every path", func() bool { _, _, ok := s.Paths(); return !ok })
	select {
	case <-s.Done():
		t.Fatal("the session ended with its path: the grace period was not the case under test")
	default:
	}
}

func (g *redialRig) openChat(t *testing.T, p *memcarrier.Pair) error {
	t.Helper()
	_, st, err := g.a.rt.Open(g.ctx, g.b.id.DeviceID, service.Chat, node.DialOpt{Card: g.b.peerCard(t), Carrier: p.Client})
	if err == nil {
		_ = st.Close()
	}
	return err
}

func (g *redialRig) liveSessions() int {
	n := 0
	for _, est := range node.TableSessions(g.a.rt) {
		select {
		case <-est.Session.Done():
		default:
			n++
		}
	}
	return n
}

// The defect: a session that has lost every path stays in the table for the grace period and Open returned "no live path".
func TestOpenOnASessionWithoutAPathRedialsOnce(t *testing.T) {
	t.Parallel()
	g := newRedialRig(t, 0)
	p1, s1 := g.connect(t)
	g.loseEveryPath(t, p1, s1)

	p2 := memcarrier.NewQUIC()
	g.qb.push(p2.Server)
	if err := g.openChat(t, p2); err != nil {
		t.Fatalf("Open on a session with no live path: %v (want a stream on a new session)", err)
	}
	waitFor(t, 10*time.Second, "the dead session is ended and removed", func() bool {
		select {
		case <-s1.Done():
		default:
			return false
		}
		return g.liveSessions() == 1
	})
	if _, _, ok := node.TableSessions(g.a.rt)[0].Session.Paths(); !ok {
		t.Fatal("the session that replaced it has no path")
	}
}

// A flapping network must not turn every Open into a dial: the second redial of one peer inside the gap is refused, and the session stays.
func TestRedialOfOnePeerIsSpacedByTheGap(t *testing.T) {
	t.Parallel()
	g := newRedialRig(t, 600*time.Millisecond)
	p1, s1 := g.connect(t)
	g.loseEveryPath(t, p1, s1)
	p2 := memcarrier.NewQUIC()
	g.qb.push(p2.Server)
	if err := g.openChat(t, p2); err != nil {
		t.Fatalf("first redial: %v", err)
	}
	// the new session loses its path at once
	var s2 *mux.Session
	for _, est := range node.TableSessions(g.a.rt) {
		select {
		case <-est.Session.Done():
		default:
			s2 = est.Session
		}
	}
	if s2 == nil {
		t.Fatal("no live session after the redial")
	}
	g.loseEveryPath(t, p2, s2)
	p3 := memcarrier.NewQUIC()
	g.qb.push(p3.Server)
	err := g.openChat(t, p3)
	if !errors.Is(err, mux.ErrNoPath) {
		t.Fatalf("a second redial inside the gap: %v, want mux.ErrNoPath", err)
	}
	select {
	case <-s2.Done():
		t.Fatal("a refused redial dropped the session")
	default:
	}
	time.Sleep(700 * time.Millisecond) // the gap passes
	if err := g.openChat(t, p3); err != nil {
		t.Fatalf("redial after the gap: %v", err)
	}
}

// A session with a live path is never redialled: Open uses it and the pushed carrier is not taken.
func TestAHealthySessionIsNotRedialled(t *testing.T) {
	t.Parallel()
	g := newRedialRig(t, 0)
	_, s1 := g.connect(t)
	p2 := memcarrier.NewQUIC()
	g.qb.push(p2.Server)
	if err := g.openChat(t, p2); err != nil {
		t.Fatalf("Open: %v", err)
	}
	live := node.TableSessions(g.a.rt)
	if len(live) != 1 || live[0].Session != s1 {
		t.Fatal("Open on a healthy session replaced it")
	}
	select {
	case <-s1.Done():
		t.Fatal("the healthy session ended")
	default:
	}
}

// The table of last redials is bounded and keeps only a time and a peer ID.
func TestRedialTableIsBounded(t *testing.T) {
	t.Parallel()
	g := newRedialRig(t, 0)
	for i := 0; i < 2000; i++ {
		var d node.DeviceID
		d[0], d[1] = byte(i), byte(i>>8)
		node.RedialAllowed(g.a.rt, d)
	}
	if n := node.RedialTracked(g.a.rt); n > 256 {
		t.Fatalf("the table keeps %d peers, limit 256", n)
	}
	var d node.DeviceID
	d[0] = 7
	if !node.RedialAllowed(g.a.rt, d) {
		t.Fatal("a peer that was never redialled is refused")
	}
	if node.RedialAllowed(g.a.rt, d) {
		t.Fatal("the same peer twice inside the gap is allowed")
	}
}

// Only the dead session goes: the session to another peer is untouched.
func TestOnlyTheDeadSessionIsDropped(t *testing.T) {
	t.Parallel()
	g := newRedialRig(t, 0)
	qc := newCarrierQueue()
	c := newTestNodeWith(t, cards.Visible, true, []carrier.Listener{qc}, nil, func(cfg *node.Config) { cfg.Chat = true })
	c.start(t)
	pc := memcarrier.NewQUIC()
	qc.push(pc.Server)
	_, sc, err := g.a.rt.Session(g.ctx, c.id.DeviceID, node.DialOpt{Card: c.peerCard(t), Carrier: pc.Client})
	if err != nil {
		t.Fatalf("session to c: %v", err)
	}
	p1, s1 := g.connect(t)
	g.loseEveryPath(t, p1, s1)
	p2 := memcarrier.NewQUIC()
	g.qb.push(p2.Server)
	if err := g.openChat(t, p2); err != nil {
		t.Fatalf("redial of b: %v", err)
	}
	select {
	case <-sc.Done():
		t.Fatal("the session to c ended with the redial of b")
	default:
	}
	if _, _, ok := sc.Paths(); !ok {
		t.Fatal("the session to c lost its path")
	}
	if g.liveSessions() != 2 {
		t.Fatalf("%d live sessions, want 2 (c and the new one to b)", g.liveSessions())
	}
}

// NET-REDIAL-2 (1): the dead session is not cut for a redial that fails: a recoverable session keeps its place.
func TestAFailedRedialLeavesTheOldSessionAlone(t *testing.T) {
	t.Parallel()
	g := newRedialRig(t, 0)
	p1, s1 := g.connect(t)
	g.loseEveryPath(t, p1, s1)

	bad := memcarrier.NewQUIC()
	_ = bad.Client.Close() // the redial's carrier is dead: the dial fails
	if err := g.openChat(t, bad); err == nil {
		t.Fatal("Open succeeded on a dead carrier")
	}
	time.Sleep(300 * time.Millisecond) // a GOAWAY would have closed it by now
	select {
	case <-s1.Done():
		t.Fatal("a failed redial ended the old session")
	default:
	}
	found := false
	for _, est := range node.TableSessions(g.a.rt) {
		if est.Session == s1 {
			found = true
		}
	}
	if !found {
		t.Fatal("a failed redial took the old session out of the table")
	}
}

// N1: one redial per call, whatever the gap: a session that is dead again after the redial is reported, not redialled in a loop.
func TestOneRedialPerCallEvenWithATinyGap(t *testing.T) {
	t.Parallel()
	g := newRedialRig(t, time.Nanosecond)
	p1, s1 := g.connect(t)
	g.loseEveryPath(t, p1, s1)
	p2 := memcarrier.NewQUIC()
	g.qb.push(p2.Server)
	var calls int
	node.SetOpenService(g.a.rt, func(ctx context.Context, s *mux.Session, pol *service.Policy, svc uint64) (*mux.Stream, error) {
		calls++
		if calls == 2 { // the session of the redial dies before the stream opens
			_ = p2.Client.Close()
			waitFor(t, 10*time.Second, "the new session has lost its path", func() bool { _, _, ok := s.Paths(); return !ok })
		}
		return nil, mux.ErrNoPath
	})
	_, _, err := g.a.rt.Open(g.ctx, g.b.id.DeviceID, service.Chat, node.DialOpt{Card: g.b.peerCard(t), Carrier: p2.Client})
	if !errors.Is(err, mux.ErrNoPath) {
		t.Fatalf("Open: %v, want mux.ErrNoPath", err)
	}
	if calls != 2 {
		t.Fatalf("the stream was asked for %d times, want 2 (the session, then one redial)", calls)
	}
}

// N6: the gap is exact: refused just inside it, allowed when it has passed.
func TestRedialGapBoundaryIsExact(t *testing.T) {
	t.Parallel()
	const gap = 5 * time.Second
	raw := &fakeRaw{now: time.Unix(1_800_000_000, 0)}
	n := newTestNodeWith(t, cards.Visible, false, nil, nil, func(c *node.Config) {
		c.CarrierClock, c.RedialGap = fakeCarrierClock{raw: raw}, gap
	})
	var peer node.DeviceID
	peer[0] = 9
	step := func(d time.Duration) {
		raw.mu.Lock()
		raw.now = raw.now.Add(d)
		raw.mu.Unlock()
	}
	if !node.RedialAllowed(n.rt, peer) {
		t.Fatal("the first redial is refused")
	}
	step(gap - time.Nanosecond)
	if node.RedialAllowed(n.rt, peer) {
		t.Fatal("a redial 1 ns before the gap has passed is allowed")
	}
	step(time.Nanosecond)
	if !node.RedialAllowed(n.rt, peer) {
		t.Fatal("a redial when the gap has just passed is refused")
	}
}
