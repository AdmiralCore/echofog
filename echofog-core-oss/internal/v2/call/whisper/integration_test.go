package whisper_test

import (
	"context"
	"crypto/ecdh"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/call/callnet"
	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/call/whisper"
	"github.com/echofog/echofog-core/internal/v2/mux"
)

// The whole road of a whisper without a network: the whisperer's Service, the call transport with its route
// policy, the datagram of the session, the target's transport (path kind and admission), the receiver. A third
// member is shown every datagram that crosses the wire.

var (
	devA = [32]byte{0xA1}
	devB = [32]byte{0xB0}
	devC = [32]byte{0xC3}
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// wire is the session between two devices: it carries a datagram on a path kind and tells a tap.
type wire struct {
	kinds map[mux.PathKind]int
	to    *callnet.Transport
	from  [32]byte
	tap   func(p []byte)
}

func (w *wire) PathKinds() map[mux.PathKind]int { return w.kinds }
func (w *wire) SendDatagramVia(k mux.PathKind, typ uint64, p []byte) error {
	if w.kinds[k] == 0 {
		return mux.ErrNoPathKind
	}
	if w.tap != nil {
		w.tap(append([]byte(nil), p...))
	}
	w.to.Deliver(callnet.Inbound{Device: w.from, Type: typ, Payload: p, Path: k})
	return nil
}

type links map[[32]byte]route.Link

func (l links) Link(d [32]byte) (route.Link, bool) { x, ok := l[d]; return x, ok }

type gate struct {
	mu sync.Mutex
	on bool
}

func (g *gate) SetWhispering(v bool) { g.mu.Lock(); g.on = v; g.mu.Unlock() }
func (g *gate) get() bool            { g.mu.Lock(); defer g.mu.Unlock(); return g.on }

type world struct {
	clk       *clock
	trA, trB  *callnet.Transport
	svc       *whisper.Service
	gateA     *gate
	rcvB      *whisper.Receiver
	rcvC      *whisper.Receiver
	heardB    [][]byte
	heardC    [][]byte
	startsB   int
	tapped    int
	wkB       *ecdh.PrivateKey
	routeA    route.Route
	routeB    route.Route
	wireAB    *wire
	callID    string
	mu        sync.Mutex
	seatedB   bool
	deafenedB bool
}

func newWorld(t *testing.T, routeA, routeB route.Route, kinds map[mux.PathKind]int) *world {
	t.Helper()
	w := &world{clk: &clock{t: time.Unix(1_800_000_000, 0)}, gateA: &gate{}, routeA: routeA, routeB: routeB, callID: "call-int", seatedB: true}
	var err error
	if w.wkB, err = whisper.NewWhisperKey(); err != nil {
		t.Fatal(err)
	}
	wkC, _ := whisper.NewWhisperKey()
	mk := func(self [32]byte, key *ecdh.PrivateKey, sink func([]byte), starts *int) *whisper.Receiver {
		return whisper.NewReceiver(whisper.Config{Self: self, CallID: func() string { return w.callID }, Key: func() *ecdh.PrivateKey { return key },
			Epoch: func() uint64 { return 3 }, Now: w.clk.Now, Admit: func([32]byte) bool { return true },
			OnStart: func(whisper.Event) {
				if starts != nil {
					*starts++
				}
			},
			OnFrame: func(_ [32]byte, _ [8]byte, o []byte) { sink(o) }})
	}
	w.rcvB = mk(devB, w.wkB, func(o []byte) { w.heardB = append(w.heardB, o) }, &w.startsB)
	w.rcvC = mk(devC, wkC, func(o []byte) { w.heardC = append(w.heardC, o) }, nil)
	w.trB = callnet.New(callnet.Config{Links: links{}, Route: func() route.Route { return w.routeB }, Now: w.clk.Now, Admit: func([32]byte) bool { return true }})
	w.trB.SetWhisperHandler(func(from [32]byte, p []byte) { w.rcvB.Handle(from, p) })
	w.wireAB = &wire{kinds: kinds, to: w.trB, from: devA, tap: func(p []byte) {
		w.tapped++
		w.rcvC.Handle(devA, p) // a third member that is shown every datagram of the wire
	}}
	w.trA = callnet.New(callnet.Config{Links: links{devB: w.wireAB}, Route: func() route.Route { return w.routeA }, Now: w.clk.Now})
	w.svc = whisper.NewService(whisper.ServiceConfig{
		Net: w.trA,
		Link: whisper.PolicyLinker{
			Links:  func(to [32]byte) (route.Link, bool) { return w.trLink(to) },
			Route:  func() route.Route { return w.routeA },
			Policy: func() whisper.Policy { return whisper.Policy{Route: w.routeA} },
			Dial:   func(context.Context, [32]byte) error { t.Error("a dial was made"); return nil },
		},
		Gate: w.gateA, CallID: func() string { return w.callID }, Self: devA, Epoch: func() uint64 { return 3 }, Now: w.clk.Now,
		Seated: func([32]byte) bool { w.mu.Lock(); defer w.mu.Unlock(); return w.seatedB },
	})
	return w
}

func (w *world) trLink(to [32]byte) (route.Link, bool) {
	if to == devB {
		return w.wireAB, true
	}
	return nil, false
}

func (w *world) speak(n int) {
	for i := 0; i < n; i++ {
		w.svc.Frame([]byte{1, 2, 3, byte(i)})
		w.clk.Advance(20 * time.Millisecond)
		w.svc.Tick()
		w.rcvB.Tick()
	}
}

// R1, R3, R12 end to end: the target hears it; the third member, shown every datagram of the wire, hears nothing.
func TestWhisperAcrossTheTransport(t *testing.T) {
	w := newWorld(t, route.Auto, route.Auto, map[mux.PathKind]int{mux.PathDirect: 1})
	if err := w.svc.Press(context.Background(), devB, w.wkB.PublicKey().Bytes()); err != nil {
		t.Fatalf("Press: %v", err)
	}
	if !w.gateA.get() {
		t.Fatal("the room microphone was not gated when Press returned")
	}
	w.speak(100)
	w.svc.Release()
	if w.startsB != 1 || len(w.heardB) < 90 {
		t.Fatalf("the target: starts %d, frames %d", w.startsB, len(w.heardB))
	}
	if w.gateA.get() {
		t.Fatal("the room microphone did not return after the release")
	}
	if w.tapped < 100 || len(w.heardC) != 0 {
		t.Fatalf("a third member saw %d datagrams and heard %d frames", w.tapped, len(w.heardC))
	}
}

// R30 end to end: the whisperer is on a route that has no path of the kind it can reach, so it does not start.
func TestWhisperRefusedByTheRouteLeavesTheMicAlone(t *testing.T) {
	w := newWorld(t, route.Relay, route.Auto, map[mux.PathKind]int{mux.PathDirect: 1})
	err := w.svc.Press(context.Background(), devB, w.wkB.PublicKey().Bytes())
	if err == nil {
		t.Fatal("a whisper started on call_route=relay with only a direct path")
	}
	if w.gateA.get() || w.svc.Active() || w.tapped != 0 {
		t.Fatalf("a refused press left a trace: gate %v, active %v, datagrams %d", w.gateA.get(), w.svc.Active(), w.tapped)
	}
}

// R30 (receive): the target is on call_route=relay and the datagram arrives on a direct path: it is not taken.
func TestWhisperOnAForbiddenPathKindIsNotTaken(t *testing.T) {
	w := newWorld(t, route.Auto, route.Relay, map[mux.PathKind]int{mux.PathDirect: 1})
	if err := w.svc.Press(context.Background(), devB, w.wkB.PublicKey().Bytes()); err != nil {
		t.Fatalf("Press: %v", err)
	}
	w.speak(60)
	w.svc.Release()
	if w.startsB != 0 || len(w.heardB) != 0 {
		t.Fatalf("the target took a whisper that came on a path kind its route forbids (starts %d, frames %d)", w.startsB, len(w.heardB))
	}
	if w.trB.Stats().DroppedRoute == 0 {
		t.Fatal("the target did not count the drop by route")
	}
}

// vwhisper.md §7.1: the whisperer's room microphone stays gated for the whole whisper even when it is long, and
// returns after the 60 s limit by itself.
func TestTheLimitReturnsTheMicrophone(t *testing.T) {
	w := newWorld(t, route.Auto, route.Auto, map[mux.PathKind]int{mux.PathDirect: 1})
	if err := w.svc.Press(context.Background(), devB, w.wkB.PublicKey().Bytes()); err != nil {
		t.Fatal(err)
	}
	w.speak(2900) // 58 s
	if !w.gateA.get() {
		t.Fatal("the gate fell before the limit")
	}
	w.speak(150) // past 60 s
	if w.gateA.get() || w.svc.Active() {
		t.Fatal("the room microphone did not return at the 60 s limit")
	}
}

// R25-like: the target leaves its seat: the whisper ends within a second and the microphone returns.
func TestTheTargetLeavingEndsTheWhisper(t *testing.T) {
	w := newWorld(t, route.Auto, route.Auto, map[mux.PathKind]int{mux.PathDirect: 1})
	if err := w.svc.Press(context.Background(), devB, w.wkB.PublicKey().Bytes()); err != nil {
		t.Fatal(err)
	}
	w.speak(10)
	w.mu.Lock()
	w.seatedB = false
	w.mu.Unlock()
	w.speak(60) // a bit over a second
	if w.svc.Active() || w.gateA.get() {
		t.Fatal("the whisper went on to a target that left the call")
	}
}
