package node_test

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// surv2Log records the carrier attempts in the order they were started.
type surv2Log struct {
	mu    sync.Mutex
	calls []dialCall
}

func (l *surv2Log) add(c dialCall) { l.mu.Lock(); l.calls = append(l.calls, c); l.mu.Unlock() }

func (l *surv2Log) len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.calls)
}

func (l *surv2Log) since(n int) []dialCall {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n > len(l.calls) {
		n = len(l.calls)
	}
	return append([]dialCall(nil), l.calls[n:]...)
}

// surv2Dialer answers one suite from a script and logs the attempt.
type surv2Dialer struct {
	suite uint32
	log   *surv2Log
	dial  func(context.Context, carrier.DialRequest) (mux.Carrier, error)
}

func (d *surv2Dialer) Dial(ctx context.Context, req carrier.DialRequest) (mux.Carrier, error) {
	d.log.add(dialCall{suite: d.suite, host: req.Addr.GetHost()})
	if d.dial != nil {
		return d.dial(ctx, req)
	}
	return nil, errors.New("surv2: scripted failure")
}

func surv2CardWithTCP(c *cards.Config) {
	c.Listeners = append(c.Listeners, cards.Listener{
		Suite: objects.SuiteReality2TCP, Host: "203.0.113.10", Port: 4431, SNI: "example.com",
		Mask: c.Listeners[0].Mask,
	})
}

// The card of the test peer lists a noise3 address and a reality2-tcp one; every address is in RU
// so the country policy leaves the plan intact.
func surv2Nodes(t *testing.T, log *surv2Log, queue *carrierQueue, tcp func(context.Context, carrier.DialRequest) (mux.Carrier, error), mutate func(*node.Config)) (*testNode, *testNode) {
	t.Helper()
	reg := carrier.NewRegistry()
	reg.RegisterDialer(objects.SuiteNoise3, &surv2Dialer{suite: objects.SuiteNoise3, log: log})
	reg.RegisterDialer(objects.SuiteReality2TCP, &surv2Dialer{suite: objects.SuiteReality2TCP, log: log, dial: tcp})
	b := newTestNodeFull(t, cards.Visible, true, []carrier.Listener{queue}, nil, surv2CardWithTCP, nil)
	a := newTestNodeFull(t, cards.Hidden, false, nil, nil, nil, func(c *node.Config) {
		c.Registry = reg
		c.Country = func(netip.Addr) (string, bool) { return "RU", true }
		c.Profile.LocalAddrs = func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("198.51.100.9")} }
		if mutate != nil {
			mutate(c)
		}
	})
	b.start(t)
	a.start(t)
	return a, b
}

// SURV-2 point 1: the second dial to a node whose noise3 does not answer starts with the carrier
// that won the first one.
func TestTheSecondDialStartsWithTheCarrierThatWon(t *testing.T) {
	t.Parallel()
	log := &surv2Log{}
	q := newCarrierQueue()
	pair := memcarrier.NewQUIC()
	q.push(pair.Server)
	var tcpCalls atomic.Int32
	tcp := func(context.Context, carrier.DialRequest) (mux.Carrier, error) {
		if tcpCalls.Add(1) == 1 {
			return pair.Client, nil
		}
		return nil, errors.New("surv2: second dial is scripted to fail")
	}
	a, b := surv2Nodes(t, log, q, tcp, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	card := b.peerCard(t)
	_, sess, err := a.rt.Session(ctx, b.id.DeviceID, node.DialOpt{Card: card})
	if err != nil {
		t.Fatalf("first Session: %v", err)
	}
	_ = sess.Close()
	select {
	case <-sess.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the first session did not close")
	}
	// The H11 pair slot is released by the runtime's session watcher just after Done; a redial
	// that beats it would have its TCP attempt refused and prove nothing about the memory.
	time.Sleep(200 * time.Millisecond)

	before := log.len()
	_, _, _ = a.rt.Session(ctx, b.id.DeviceID, node.DialOpt{Card: card})
	calls := log.since(before)
	if len(calls) == 0 {
		t.Fatal("the second dial made no carrier attempt")
	}
	if calls[0].suite != objects.SuiteReality2TCP {
		tcpAddr := carrier.AddressKey(&pb.Addr{Suite: objects.SuiteReality2TCP, Host: "203.0.113.10", Port: 4431})
		suite, ok, err := node.CarrierMemory(a.rt).Lookup(ctx, tcpAddr)
		t.Fatalf("the second dial started with suite %#x, want the winner reality2-tcp (calls %+v, memory %d %v %v)",
			calls[0].suite, calls, suite, ok, err)
	}
}

// The cache says nothing about the new network: NetworkChanged drops it even when the local
// addresses look the same.
func TestCarrierMemoryDoesNotSurviveANetworkChange(t *testing.T) {
	t.Parallel()
	a := newTestNodeFull(t, cards.Hidden, false, nil, nil, nil, func(c *node.Config) {
		c.Profile.LocalAddrs = func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("198.51.100.9")} }
	})
	a.start(t)
	mem := node.CarrierMemory(a.rt)
	addr := &pb.Addr{Suite: objects.SuiteReality2TCP, Host: "203.0.113.10", Port: 443}
	key := carrier.AddressKey(addr)
	ctx := context.Background()
	if err := mem.Remember(ctx, key, objects.SuiteReality2TCP); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if _, ok, _ := mem.Lookup(ctx, key); !ok {
		t.Fatal("the memory did not remember")
	}
	if err := a.rt.NetworkChanged(ctx, node.DialOpt{}); err != nil {
		t.Fatalf("NetworkChanged: %v", err)
	}
	if _, ok, _ := mem.Lookup(ctx, key); ok {
		t.Fatal("the working-suite memory survived a network change")
	}
}

// H1: NetworkChanged runs after the platform already reports the new addresses, and the runtime
// keeps one Memory for the whole process. The old network must be forgotten, but the new one must
// write and read at once instead of staying muted until the addresses change again.
func TestCarrierMemoryWorksOnTheNewNetworkAfterANetworkChange(t *testing.T) {
	t.Parallel()
	addrs := []netip.Addr{netip.MustParseAddr("198.51.100.9")}
	a := newTestNodeFull(t, cards.Hidden, false, nil, nil, nil, func(c *node.Config) {
		c.Profile.LocalAddrs = func() []netip.Addr { return addrs }
	})
	a.start(t)
	mem := node.CarrierMemory(a.rt)
	addr := &pb.Addr{Suite: objects.SuiteReality2TCP, Host: "203.0.113.10", Port: 443}
	key := carrier.AddressKey(addr)
	ctx := context.Background()
	if err := mem.Remember(ctx, key, objects.SuiteReality2TCP); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if _, ok, _ := mem.Lookup(ctx, key); !ok {
		t.Fatal("the memory did not remember")
	}
	// The device already reports the new network when the change is noticed.
	addrs = []netip.Addr{netip.MustParseAddr("198.51.100.77")}
	if err := a.rt.NetworkChanged(ctx, node.DialOpt{}); err != nil {
		t.Fatalf("NetworkChanged: %v", err)
	}
	if _, ok, _ := mem.Lookup(ctx, key); ok {
		t.Fatal("the working-suite memory survived a network change")
	}
	if err := mem.Remember(ctx, key, objects.SuiteWS2); err != nil {
		t.Fatalf("Remember on the new network: %v", err)
	}
	if suite, ok, _ := mem.Lookup(ctx, key); !ok || suite != objects.SuiteWS2 {
		t.Fatalf("the memory is dead on the new network after Forget: suite %d, ok %v", suite, ok)
	}
}

// Fix2, findings 2 and 4: after a network change the memory namespace holds no record of the
// generation that was left — Forget deletes what it wrote through the store's Delete, not only
// what a lookup of the same key happens to touch.
func TestCarrierMemoryDeletesTheOldGenerationFromTheStore(t *testing.T) {
	t.Parallel()
	addrs := []netip.Addr{netip.MustParseAddr("198.51.100.9")}
	a := newTestNodeFull(t, cards.Hidden, false, nil, nil, nil, func(c *node.Config) {
		c.Profile.LocalAddrs = func() []netip.Addr { return addrs }
	})
	a.start(t)
	mem := node.CarrierMemory(a.rt)
	addr := &pb.Addr{Suite: objects.SuiteReality2TCP, Host: "203.0.113.10", Port: 443}
	key := carrier.AddressKey(addr)
	ctx := context.Background()
	if err := mem.Remember(ctx, key, objects.SuiteReality2TCP); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	ns := a.store.Store(node.CarrierMemoryNamespace)
	entries, err := ns.Scan(nil, 10)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("%d records before the change, want 1", len(entries))
	}
	// The device already reports the new network when the change is noticed.
	addrs = []netip.Addr{netip.MustParseAddr("198.51.100.77")}
	if err := a.rt.NetworkChanged(ctx, node.DialOpt{}); err != nil {
		t.Fatalf("NetworkChanged: %v", err)
	}
	entries, err = ns.Scan(nil, 10)
	if err != nil {
		t.Fatalf("Scan after the change: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("%d records of the previous generation stayed in the store", len(entries))
	}
	// The new network keeps one record of its own.
	if err := mem.Remember(ctx, key, objects.SuiteWS2); err != nil {
		t.Fatalf("Remember on the new network: %v", err)
	}
	if suite, ok, _ := mem.Lookup(ctx, key); !ok || suite != objects.SuiteWS2 {
		t.Fatalf("the new network lost its record: suite %d, ok %v", suite, ok)
	}
	entries, err = ns.Scan(nil, 10)
	if err != nil {
		t.Fatalf("Scan on the new network: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("%d records on the new network, want 1", len(entries))
	}
}

// A record the user named is dialed as named: the cache does not reorder it, and the automatic
// UDP mark does not remove the carrier it names (the manual setting still does).
func TestExplicitDialIsNotReorderedByTheCache(t *testing.T) {
	t.Parallel()
	log := &surv2Log{}
	q := newCarrierQueue()
	pair := memcarrier.NewQUIC()
	q.push(pair.Server)
	var tcpCalls atomic.Int32
	tcp := func(context.Context, carrier.DialRequest) (mux.Carrier, error) {
		if tcpCalls.Add(1) == 1 {
			return pair.Client, nil
		}
		return nil, errors.New("surv2: redial is scripted to fail")
	}
	a, b := surv2Nodes(t, log, q, tcp, nil)
	mem := node.CarrierMemory(a.rt)
	addr := &pb.Addr{Suite: objects.SuiteReality2TCP, Host: "203.0.113.10", Port: 4431}
	if err := mem.Remember(context.Background(), carrier.AddressKey(addr), objects.SuiteReality2TCP); err != nil {
		t.Fatalf("Remember: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	card := b.peerCard(t)
	// The automatic half proves the cache is wired at all: without it this test passed on the commit
	// where Memory was not connected to Dial and could not catch the reordering regression.
	before := log.len()
	_, sess, err := a.rt.Session(ctx, b.id.DeviceID, node.DialOpt{Card: card})
	if err != nil {
		t.Fatalf("automatic Session: %v", err)
	}
	calls := log.since(before)
	if len(calls) == 0 {
		t.Fatal("the automatic dial made no carrier attempt")
	}
	if calls[0].suite != objects.SuiteReality2TCP {
		t.Fatalf("the automatic dial started with suite %#x: the memory was not used", calls[0].suite)
	}
	_ = sess.Close()
	select {
	case <-sess.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the automatic session did not close")
	}
	time.Sleep(200 * time.Millisecond) // the H11 pair slot is released just after Done

	before = log.len()
	_, _, _ = a.rt.Session(ctx, b.id.DeviceID, node.DialOpt{Card: card, Explicit: true})
	calls = log.since(before)
	if len(calls) == 0 {
		t.Fatal("the explicit dial made no carrier attempt")
	}
	if calls[0].suite != objects.SuiteNoise3 {
		t.Fatalf("the explicit dial started with suite %#x: the cache reordered a named record (%+v)", calls[0].suite, calls)
	}

	// The automatic mark does not take a named carrier out of an explicit dial.
	a.rt.SetNetworkID("net-a")
	node.MarkUDPBlocked(a.rt, "net-a")
	noise := &pb.Addr{Suite: objects.SuiteNoise3, Host: "127.0.0.2", Port: 4431}
	before = log.len()
	_, _, _ = a.rt.Session(ctx, b.id.DeviceID, node.DialOpt{
		Card: card, Explicit: true,
		Attempts: []carrier.Attempt{{Kind: carrier.AttemptCarrier, Suite: objects.SuiteNoise3, Addr: noise}},
	})
	calls = log.since(before)
	if len(calls) == 0 || calls[0].suite != objects.SuiteNoise3 {
		t.Fatalf("an explicit dial did not try its named noise3 carrier: %+v", calls)
	}
}

// SURV-2 point 2: the automatic mark and the manual flag reach the plan, the status and the
// journal by class, with no address.
func TestUDPBlockReachesThePlanTheStatusAndTheJournal(t *testing.T) {
	t.Parallel()
	var journal lockedBuffer
	logger := slog.New(slog.NewTextHandler(&journal, &slog.HandlerOptions{Level: slog.LevelDebug}))
	a := newTestNodeFull(t, cards.Hidden, false, nil, nil, nil, func(c *node.Config) {
		c.Log = logger
	})
	a.rt.SetNetworkID("net-a")
	if node.PlanInfo(a.rt).UDPBlocked {
		t.Fatal("UDP is blocked before any evidence")
	}
	node.MarkUDPBlocked(a.rt, "net-a")
	st := a.rt.Status().UDP
	if !st.Auto || st.Manual {
		t.Fatalf("status %+v, want the automatic mark only", st)
	}
	if st.Until.IsZero() {
		t.Fatal("the automatic mark has no end")
	}
	if !node.PlanInfo(a.rt).UDPBlocked {
		t.Fatal("the automatic mark did not reach the carrier plan")
	}
	// Another network starts clean: the mark belongs to net-a.
	a.rt.SetNetworkID("net-b")
	if node.PlanInfo(a.rt).UDPBlocked || a.rt.Status().UDP.Auto {
		t.Fatal("the mark leaked to another network")
	}
	if entry := journal.String(); !strings.Contains(entry, "class=no-answer") {
		t.Fatalf("the journal does not name the failure class:\n%s", entry)
	}
	if strings.Contains(journal.String(), "net-a") || strings.Contains(journal.String(), "203.0.113") {
		t.Fatalf("the journal names a network or an address:\n%s", journal.String())
	}
}

// The manual udp=blocked setting is stronger than the automatic mark: clearing the mark does not
// re-enable UDP, and the manual flag alone blocks the plan.
func TestTheManualUDPFlagWins(t *testing.T) {
	t.Parallel()
	a := newTestNodeFull(t, cards.Hidden, false, nil, nil, nil, func(c *node.Config) {
		c.Profile.UDP = node.UDPBlocked
	})
	if st := a.rt.Status().UDP; !st.Manual || st.Auto {
		t.Fatalf("status %+v, want the manual flag", st)
	}
	if !node.PlanInfo(a.rt).UDPBlocked {
		t.Fatal("the manual flag did not reach the plan")
	}
	a.rt.SetNetworkID("net-a")
	node.MarkUDPBlocked(a.rt, "net-a")
	if !a.rt.Status().UDP.Manual || !a.rt.Status().UDP.Auto {
		t.Fatal("the automatic mark must not replace the manual flag")
	}
	if !node.PlanInfo(a.rt).UDPBlocked {
		t.Fatal("UDP became usable with the manual flag set")
	}
}
