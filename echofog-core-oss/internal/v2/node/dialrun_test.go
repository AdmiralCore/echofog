package node_test

import (
	"context"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// portsDialer refuses the dead ports and records every carrier it was asked for.
type portsDialer struct {
	ok    *pairDialer
	mu    sync.Mutex
	dead  []uint32
	ports []uint32
}

func (d *portsDialer) Dial(ctx context.Context, req carrier.DialRequest) (mux.Carrier, error) {
	port := req.Addr.GetPort()
	d.mu.Lock()
	d.ports = append(d.ports, port)
	dead := slices.Contains(d.dead, port)
	d.mu.Unlock()
	if dead {
		return nil, errors.New("connection refused")
	}
	return d.ok.Dial(ctx, req)
}

func (d *portsDialer) dialed() []uint32 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.ports)
}

// runRig is a client and a node whose card names one reality2-tcp address, with no session between
// them: every dial opens a carrier.
type runRig struct {
	a, b   *testNode
	dialer *portsDialer
	ctx    context.Context
}

func newRunRig(t *testing.T, deadPorts ...uint32) *runRig {
	t.Helper()
	qb := newCarrierQueue()
	b := newTestNodeFull(t, cards.Visible, false, []carrier.Listener{qb}, nil, func(c *cards.Config) {
		c.Listeners = []cards.Listener{{Suite: objects.SuiteReality2TCP, Host: "203.0.113.10", Port: 443,
			SNI: "example.com", Mask: c.Listeners[0].Mask}}
	}, nil)
	dialer := &portsDialer{ok: &pairDialer{target: qb}, dead: deadPorts}
	reg := carrier.NewRegistry()
	reg.RegisterDialer(objects.SuiteReality2TCP, dialer)
	a := newTestNodeWith(t, cards.Visible, false, nil, nil, func(c *node.Config) { c.Registry = reg })
	b.start(t)
	a.start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	return &runRig{a: a, b: b, dialer: dialer, ctx: ctx}
}

// line runs the real bootstrap service over one user entry for b's host and SNI at port.
func (g *runRig) line(t *testing.T, ctx context.Context, port int) bootstrap.Report {
	t.Helper()
	card := g.b.peerCard(t)
	addr := card.Addrs()[0]
	mask := card.MaskKeys()[addr.GetMask()-1].GetKey()
	es, err := bootstrap.Parse("reality2-tcp://203.0.113.10:"+strconv.Itoa(port)+"?sni=example.com&mask="+
		hex.EncodeToString(mask[1:])+"&device="+hex.EncodeToString(g.b.id.DeviceID[:]), time.Now())
	if err != nil {
		t.Fatalf("entry line: %v", err)
	}
	return bootstrap.New(g.a.rt, es, time.Now).Log(slog.New(slog.DiscardHandler)).Run(ctx)
}

func (g *runRig) card(t *testing.T, ctx context.Context) error {
	t.Helper()
	_, _, err := g.a.rt.Session(ctx, g.b.id.DeviceID, node.DialOpt{Card: g.b.peerCard(t)})
	return err
}

// F1: the entry line is stale and shares its carrier pair (host and SNI, no port) with the node's
// card. The line's failure must not close the pair before the card, the next candidate of the same
// run, is tried.
func TestAStaleEntryLineDoesNotCloseThePairForTheCard(t *testing.T) {
	t.Parallel()
	g := newRunRig(t, 1)
	run, end := g.a.rt.BeginDialRun(g.ctx)
	defer end()
	if rep := g.line(t, run, 1); rep.Joined != 0 {
		t.Fatalf("the stale line joined: %+v", rep)
	}
	if err := g.card(t, run); err != nil {
		t.Fatalf("the card after the stale line: %v (class %s), dialed %v", err, node.DialFailureClass(err), g.dialer.dialed())
	}
	if got := g.dialer.dialed(); !slices.Equal(got, []uint32{1, 443}) {
		t.Fatalf("dialed %v, want the line and then the card", got)
	}
}

// Both candidates are dead: a run makes at most two failed handshakes to a pair, and then the pair
// is paused once, not once per failure.
func TestADeadPairIsPausedOnceAtTheEndOfTheRun(t *testing.T) {
	t.Parallel()
	g := newRunRig(t, 1, 443)
	node.NoteFirstSession(g.a.rt) // a node that never had a session pauses an entry only briefly
	run, end := g.a.rt.BeginDialRun(g.ctx)
	g.line(t, run, 1)
	if err := g.card(t, run); err == nil {
		t.Fatal("a dead card joined")
	}
	err := g.card(t, run)
	if class := node.DialFailureClass(err); class != node.FailPathLimit {
		t.Fatalf("a third candidate of the pair: %v (class %s), want it refused by the run's limit", err, class)
	}
	if got := g.dialer.dialed(); !slices.Equal(got, []uint32{1, 443}) {
		t.Fatalf("dialed %v, want two attempts", got)
	}
	end()

	err = g.card(t, g.ctx)
	var backoff *session.PathBackoffError
	if !errors.As(err, &backoff) {
		t.Fatalf("after the run: %v, want the pair paused", err)
	}
	if wait := time.Until(backoff.Until); wait < 100*time.Second || wait > 121*time.Second {
		t.Fatalf("the pause is %v, want one ordinary pause of 120 s", wait)
	}
	if got := g.dialer.dialed(); len(got) != 2 {
		t.Fatalf("dialed %v, want nothing during the pause", got)
	}
}

// A handshake that worked spends nothing of the limit and clears what the pair owed: after a stale
// line a good line still makes both its handshakes (the XX one and the join), and the run ends
// with no pause.
func TestAHandshakeThatWorkedSpendsNothingOfTheRunLimit(t *testing.T) {
	t.Parallel()
	g := newRunRig(t, 1)
	run, end := g.a.rt.BeginDialRun(g.ctx)
	g.line(t, run, 1)
	if rep := g.line(t, run, 443); rep.Joined != 1 {
		t.Fatalf("the good line after the stale one: %+v, dialed %v", rep, g.dialer.dialed())
	}
	end()
	if got := g.dialer.dialed(); !slices.Equal(got, []uint32{1, 443, 443}) {
		t.Fatalf("dialed %v", got)
	}
	if until, paused := node.PairBackoff(g.a.rt, "203.0.113.10", "example.com"); paused {
		t.Fatalf("the pair that answered is paused until %v", until)
	}
}

// A dial that outlives its run is penalized at once, as outside a run.
func TestAFailureAfterTheRunEndedIsPenalizedAtOnce(t *testing.T) {
	t.Parallel()
	g := newRunRig(t, 443)
	run, end := g.a.rt.BeginDialRun(g.ctx)
	end()
	if err := g.card(t, run); err == nil {
		t.Fatal("a dead card joined")
	}
	if _, paused := node.PairBackoff(g.a.rt, "203.0.113.10", "example.com"); !paused {
		t.Fatal("a failure after the end of the run left no pause")
	}
}
