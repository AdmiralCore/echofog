package whisper

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/mux"
)

// trace records, in one order, what the gate and the net did.
type trace struct {
	mu   sync.Mutex
	ev   []string
	sent [][]byte
	at   []time.Time
	clk  *fclock
	fail error
	hook func(p []byte)
}

func (tr *trace) SendWhisper(to [32]byte, p []byte) error {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.fail != nil {
		return tr.fail
	}
	tr.sent = append(tr.sent, append([]byte(nil), p...))
	tr.at = append(tr.at, tr.clk.Now())
	if tr.hook != nil {
		defer tr.hook(append([]byte(nil), p...))
	}
	kind := "unit"
	if p[0] == KindOffer {
		kind = "offer"
	}
	tr.ev = append(tr.ev, kind)
	return nil
}

func (tr *trace) SetWhispering(on bool) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if on {
		tr.ev = append(tr.ev, "gate-on")
	} else {
		tr.ev = append(tr.ev, "gate-off")
	}
}

func (tr *trace) count(kind string) int {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	n := 0
	for _, e := range tr.ev {
		if e == kind {
			n++
		}
	}
	return n
}

func (tr *trace) first(kind string) int {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	for i, e := range tr.ev {
		if e == kind {
			return i
		}
	}
	return -1
}

func (tr *trace) last(kind string) int {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	for i := len(tr.ev) - 1; i >= 0; i-- {
		if tr.ev[i] == kind {
			return i
		}
	}
	return -1
}

type linkFn func(ctx context.Context, to [32]byte) error

func (f linkFn) Ensure(ctx context.Context, to [32]byte) error { return f(ctx, to) }

type svcRig struct {
	clk    *fclock
	tr     *trace
	svc    *Service
	seated bool
	wk     []byte
	target [32]byte
}

func newSvc(t *testing.T, link Linker) *svcRig {
	t.Helper()
	clk := &fclock{t: time.Unix(1_800_000_000, 0)}
	g := &svcRig{clk: clk, tr: &trace{clk: clk}, seated: true, target: dev(0xB0)}
	key, err := NewWhisperKey()
	if err != nil {
		t.Fatalf("NewWhisperKey: %v", err)
	}
	g.wk = key.PublicKey().Bytes()
	if link == nil {
		link = linkFn(func(context.Context, [32]byte) error { return nil })
	}
	g.svc = NewService(ServiceConfig{Net: g.tr, Link: link, Gate: g.tr, CallID: func() string { return "call-1" }, Self: dev(0xA1),
		Epoch: func() uint64 { return 7 }, Now: clk.Now, Seated: func([32]byte) bool { return g.seated }})
	return g
}

// The room's microphone is gated before Press returns, the offer goes out three times (0, 100, 200 ms), and the first
// unit leaves 60 ms after the first offer, the speech meanwhile held (at most 3 frames).
func TestPressGatesThenOffersThreeTimes(t *testing.T) {
	g := newSvc(t, nil)
	if err := g.svc.Press(context.Background(), g.target, g.wk); err != nil {
		t.Fatalf("Press: %v", err)
	}
	if !g.svc.Active() || g.tr.count("gate-on") != 1 {
		t.Fatal("the room microphone was not gated by the time Press returned")
	}
	if g.tr.first("offer") < g.tr.first("gate-on") {
		t.Fatal("an offer left before the room microphone was gated")
	}
	for i := 0; i < 5; i++ { // the browser delivers a frame every 20 ms; the first 60 ms are held
		g.svc.Frame(opus(40))
		g.clk.Advance(20 * time.Millisecond)
		g.svc.Tick()
	}
	g.clk.Advance(200 * time.Millisecond)
	g.svc.Tick()
	if n := g.tr.count("offer"); n != 3 {
		t.Fatalf("%d offers sent, want 3", n)
	}
	if g.tr.count("unit") == 0 {
		t.Fatal("no unit was sent")
	}
	if g.tr.sent[0][0] != KindOffer {
		t.Fatal("the first datagram is not an offer")
	}
	for _, p := range g.tr.sent {
		if len(p) != DatagramLen {
			t.Fatalf("a datagram of %d bytes left", len(p))
		}
	}
}

// R25 / B2: no session in time: nothing is sent and the room microphone is never touched.
func TestPressWithoutASessionLeavesTheMicAlone(t *testing.T) {
	g := newSvc(t, linkFn(func(context.Context, [32]byte) error { return ErrNoSession }))
	err := g.svc.Press(context.Background(), g.target, g.wk)
	if !errors.Is(err, ErrNoSession) {
		t.Fatalf("err = %v, want ErrNoSession", err)
	}
	if g.tr.count("gate-on") != 0 || len(g.tr.sent) != 0 || g.svc.Active() {
		t.Fatalf("a refused press touched the room microphone or sent something: %v", g.tr.ev)
	}
}

// R30: the route has no path: no fallback, the press fails and the gate ends off.
func TestPressWithNoPathEndsWithTheGateOff(t *testing.T) {
	g := newSvc(t, nil)
	g.tr.fail = route.ErrNoPath
	err := g.svc.Press(context.Background(), g.target, g.wk)
	if !errors.Is(err, route.ErrNoPath) {
		t.Fatalf("err = %v, want route.ErrNoPath", err)
	}
	if g.svc.Active() || g.tr.count("gate-on") != g.tr.count("gate-off") {
		t.Fatalf("the gate was left on after a failed press: %v", g.tr.ev)
	}
}

func TestReleaseSendsTheEndMarkerThenReturnsTheMic(t *testing.T) {
	g := newSvc(t, nil)
	_ = g.svc.Press(context.Background(), g.target, g.wk)
	g.clk.Advance(100 * time.Millisecond)
	g.svc.Tick()
	g.svc.Frame(opus(30))
	g.svc.Release()
	if g.svc.Active() {
		t.Fatal("still active after Release")
	}
	if g.tr.last("gate-off") < g.tr.last("unit") {
		t.Fatal("the room microphone came back before the end marker went out")
	}
	if g.tr.count("gate-off") != 1 {
		t.Fatalf("gate-off count = %d", g.tr.count("gate-off"))
	}
}

func TestSixtySecondLimitAndTheSeatCheck(t *testing.T) {
	g := newSvc(t, nil)
	_ = g.svc.Press(context.Background(), g.target, g.wk)
	g.clk.Advance(59 * time.Second)
	g.svc.Tick()
	if !g.svc.Active() {
		t.Fatal("ended before 60 s")
	}
	g.clk.Advance(2 * time.Second)
	g.svc.Tick()
	if g.svc.Active() || g.tr.count("gate-off") != 1 {
		t.Fatal("the 60 s limit did not end the whisper and return the microphone")
	}
	g = newSvc(t, nil)
	_ = g.svc.Press(context.Background(), g.target, g.wk)
	g.seated = false
	g.clk.Advance(1100 * time.Millisecond)
	g.svc.Tick()
	if g.svc.Active() {
		t.Fatal("the whisper went on to a target that is not seated")
	}
}

func TestBusyTargetAndSenderRate(t *testing.T) {
	g := newSvc(t, nil)
	if err := g.svc.Press(context.Background(), dev(0xA1), g.wk); !errors.Is(err, ErrTarget) {
		t.Fatalf("a whisper to oneself: %v", err)
	}
	if err := g.svc.Press(context.Background(), g.target, g.wk[:5]); !errors.Is(err, ErrTarget) {
		t.Fatalf("a whisper with a bad wk: %v", err)
	}
	g.seated = false
	if err := g.svc.Press(context.Background(), g.target, g.wk); !errors.Is(err, ErrNotSeated) {
		t.Fatalf("a whisper to an unseated target: %v", err)
	}
	g.seated = true
	if err := g.svc.Press(context.Background(), g.target, g.wk); err != nil {
		t.Fatal(err)
	}
	if err := g.svc.Press(context.Background(), g.target, g.wk); !errors.Is(err, ErrBusy) {
		t.Fatalf("a second press: %v", err)
	}
	g.svc.Release()
	g.clk.Advance(2 * time.Second)
	if err := g.svc.Press(context.Background(), g.target, g.wk); !errors.Is(err, ErrLimit) {
		t.Fatalf("a press 2 s after the last: %v, want ErrLimit", err)
	}
	g.clk.Advance(4 * time.Second)
	if err := g.svc.Press(context.Background(), g.target, g.wk); err != nil {
		t.Fatalf("a press after 6 s: %v", err)
	}
}

func TestIdleAndOversizedFramesSendNothing(t *testing.T) {
	g := newSvc(t, nil)
	g.svc.Frame(opus(40))
	if len(g.tr.sent) != 0 {
		t.Fatal("a frame was sent with no whisper going on")
	}
	_ = g.svc.Press(context.Background(), g.target, g.wk)
	g.clk.Advance(100 * time.Millisecond)
	g.svc.Tick()
	n := len(g.tr.sent)
	g.svc.Frame(opus(121))
	if len(g.tr.sent) != n {
		t.Fatal("an oversized Opus frame was sent")
	}
}

// End to end: a Service talks to a Receiver through the datagrams only.
func TestServiceToReceiver(t *testing.T) {
	g := newRig(t) // the target is g.self with g.key
	tr := &trace{clk: g.clk}
	tr.hook = func(p []byte) { g.rcv.Handle(dev(0xA1), p) }
	svc := NewService(ServiceConfig{Net: tr, Link: linkFn(func(context.Context, [32]byte) error { return nil }), Gate: tr, CallID: func() string { return g.callID },
		Self: dev(0xA1), Epoch: func() uint64 { return g.epoch }, Now: g.clk.Now, Seated: func([32]byte) bool { return true }})
	if err := svc.Press(context.Background(), g.self, g.key.PublicKey().Bytes()); err != nil {
		t.Fatalf("Press: %v", err)
	}
	for i := 0; i < 100; i++ {
		svc.Frame(opus(40))
		g.clk.Advance(20 * time.Millisecond)
		svc.Tick()
	}
	svc.Release()
	if g.nStarts() != 1 || g.nFrames() < 90 || g.nEnds() != 1 {
		t.Fatalf("starts=%d frames=%d ends=%d", g.nStarts(), g.nFrames(), g.nEnds())
	}
}

// R31 / R44: a new session is opened only where the policy allows; an existing one is used when its path kind is allowed.
func TestPolicyMayOpen(t *testing.T) {
	cases := []struct {
		p    Policy
		want bool
	}{
		{Policy{Route: route.Auto}, true},
		{Policy{Route: route.Direct}, true},
		{Policy{Route: route.Relay}, false},
		{Policy{Route: route.Auto, Proxy: true}, false},
		{Policy{Route: route.Auto, Anonymous: true}, false},
		{Policy{Route: route.Direct, Proxy: true, Anonymous: true}, false},
	}
	for _, c := range cases {
		if got := c.p.MayOpen(); got != c.want {
			t.Errorf("%+v.MayOpen() = %v, want %v", c.p, got, c.want)
		}
	}
}

type kindsLink map[mux.PathKind]int

func (k kindsLink) PathKinds() map[mux.PathKind]int                    { return k }
func (k kindsLink) SendDatagramVia(mux.PathKind, uint64, []byte) error { return nil }

func TestUsable(t *testing.T) {
	d, r := kindsLink{mux.PathDirect: 1}, kindsLink{mux.PathRelay: 1}
	for _, c := range []struct {
		r    route.Route
		l    route.Link
		want bool
	}{
		{route.Relay, d, false}, {route.Relay, r, true}, {route.Direct, r, false}, {route.Direct, d, true},
		{route.Auto, d, true}, {route.Auto, r, true}, {route.Auto, kindsLink{}, false},
	} {
		if got := Usable(c.r, c.l); got != c.want {
			t.Errorf("Usable(%v, %v) = %v, want %v", c.r, c.l.PathKinds(), got, c.want)
		}
	}
}

func TestPolicyLinkerNeverDialsWhereThePolicyForbids(t *testing.T) {
	dials := 0
	mk := func(p Policy, have route.Link) PolicyLinker {
		return PolicyLinker{
			Links:  func([32]byte) (route.Link, bool) { return have, have != nil },
			Route:  func() route.Route { return p.Route },
			Policy: func() Policy { return p },
			Dial:   func(context.Context, [32]byte) error { dials++; return nil },
		}
	}
	ctx := context.Background()
	// R31: anonymous mode and a proxy: no session, no dial
	for _, p := range []Policy{{Route: route.Auto, Anonymous: true}, {Route: route.Auto, Proxy: true}, {Route: route.Relay}} {
		if err := mk(p, nil).Ensure(ctx, dev(1)); !errors.Is(err, ErrNoSession) {
			t.Fatalf("%+v: err = %v, want ErrNoSession", p, err)
		}
	}
	if dials != 0 {
		t.Fatalf("%d dials in modes that refuse them", dials)
	}
	// R44: in proxy mode an existing relay circuit works, a direct session does not
	if err := mk(Policy{Route: route.Relay, Proxy: true}, kindsLink{mux.PathRelay: 1}).Ensure(ctx, dev(1)); err != nil {
		t.Fatalf("an existing relay circuit under a proxy: %v", err)
	}
	if err := mk(Policy{Route: route.Relay, Proxy: true}, kindsLink{mux.PathDirect: 1}).Ensure(ctx, dev(1)); !errors.Is(err, ErrNoSession) {
		t.Fatalf("a direct session under call_route=relay: %v", err)
	}
	if dials != 0 {
		t.Fatalf("%d dials", dials)
	}
	// a permitted mode with no session dials once
	if err := mk(Policy{Route: route.Auto}, nil).Ensure(ctx, dev(1)); !errors.Is(err, ErrNoSession) {
		t.Fatalf("dial that made no session: %v", err) // the fake dial makes none
	}
	if dials != 1 {
		t.Fatalf("dials = %d, want 1", dials)
	}
}

// A press that begins while an earlier whisper is still finishing is not undone by the finish: the gate ends up
// on exactly while a whisper is going on, whatever order the two run in (vwhisper.md §7.1: the gate is set before
// a press returns and cleared only after the end marker).
func TestGateFollowsTheStateUnderConcurrentPressAndRelease(t *testing.T) {
	for i := 0; i < 200; i++ {
		g := newSvc(t, nil)
		_ = g.svc.Press(context.Background(), g.target, g.wk)
		g.clk.Advance(6 * time.Second)
		done := make(chan struct{})
		go func() { g.svc.Release(); close(done) }()
		_ = g.svc.Press(context.Background(), g.target, g.wk)
		<-done
		active := g.svc.Active()
		g.tr.mu.Lock()
		last := ""
		for _, e := range g.tr.ev {
			if e == "gate-on" || e == "gate-off" {
				last = e
			}
		}
		g.tr.mu.Unlock()
		if active && last != "gate-on" || !active && last == "gate-on" {
			t.Fatalf("round %d: whisper active = %v, last gate call = %q", i, active, last)
		}
	}
}
