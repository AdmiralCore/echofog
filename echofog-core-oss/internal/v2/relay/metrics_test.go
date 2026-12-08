package relay

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// STREAM-METRICS-1c. A relay carrying a stream told nothing of it: not how fast, not whether the
// copying waited for the far end, not why a datagram or a circuit was dropped.

type fakeProbe struct {
	cpu        time.Duration
	rcv, snd   uint64
	cpuOK, udp bool
}

func (p *fakeProbe) CPU() (time.Duration, bool)           { return p.cpu, p.cpuOK }
func (p *fakeProbe) UDPBufErrors() (uint64, uint64, bool) { return p.rcv, p.snd, p.udp }

func rowsOf(t *testing.T, w *world, clk *fakeClock) []CircuitRate {
	t.Helper()
	return w.srv.MetricsTick(clk.Now()).Rows
}

func TestMetricsTellTheRateOfACircuitThatCarriesEnough(t *testing.T) {
	clk := newFakeClock(time.Now())
	w := newWorld(t, ServerConfig{Clock: clk, Limits: Limits{Idle: 24 * time.Hour}})
	a, b := w.join(newTNode(t), "10.0.0.1", true), w.join(newTNode(t), "10.0.0.2", true)
	busy, err := a.dial(b)
	if err != nil {
		t.Fatal(err)
	}
	inBusy := <-b.in
	quiet, err := a.dial(b)
	if err != nil {
		t.Fatal(err)
	}
	inQuiet := <-b.in

	if rows := rowsOf(t, w, clk); len(rows) != 0 {
		t.Fatalf("the first look only takes the baseline: %+v", rows)
	}
	go func() { _, _ = busy.pipe.Write(make([]byte, 1_000_000)) }()
	readN(t, inBusy.Stream, 1_000_000)
	_, _ = quiet.pipe.Write(make([]byte, 1000))
	readN(t, inQuiet.Stream, 1000)
	clk.Advance(5 * time.Second)

	rows := rowsOf(t, w, clk)
	if len(rows) != 1 {
		t.Fatalf("only the circuit over 100 kbit/s has a row: %+v", rows)
	}
	r := rows[0]
	if r.InKbpsAB < 1500 || r.InKbpsAB > 1700 || r.OutKbpsAB != r.InKbpsAB || r.InKbpsBA != 0 {
		t.Fatalf("a megabyte in 5 s is 1600 kbit/s each way in: %+v", r)
	}
	if len(r.Mark) != 8 || strings.Contains(r.Mark, fmt.Sprint(busy.cid)) {
		t.Fatalf("the circuit is told by a mark, not its number: %q", r.Mark)
	}
	if r.Window != 5*time.Second {
		t.Fatalf("window %v", r.Window)
	}
}

func TestMetricsTellWhenTheCopyingWaitsForTheFarEnd(t *testing.T) {
	clk := newFakeClock(time.Now())
	w := newWorld(t, ServerConfig{Clock: clk, Limits: Limits{Idle: 24 * time.Hour}})
	a, b := w.join(newTNode(t), "10.0.0.1", true), w.join(newTNode(t), "10.0.0.2", true)
	circ, err := a.dial(b)
	if err != nil {
		t.Fatal(err)
	}
	<-b.in // nobody reads the far end
	rowsOf(t, w, clk)
	go func() { _, _ = circ.pipe.Write(make([]byte, 6_000_000)) }()
	waitFor(t, func() bool {
		clk.Advance(time.Second)
		rows := rowsOf(t, w, clk)
		return len(rows) == 1 && rows[0].PendingBytesAB > 0 && rows[0].BlockedMsAB > 0
	})
}

func TestMetricsTellHowLongTheRateLimitPaced(t *testing.T) {
	clk := newFakeClock(time.Now())
	w := newWorld(t, ServerConfig{Clock: clk, Limits: Limits{RateBytes: 100_000, Idle: 24 * time.Hour}})
	a, b := w.join(newTNode(t), "10.0.0.1", true), w.join(newTNode(t), "10.0.0.2", true)
	circ, err := a.dial(b)
	if err != nil {
		t.Fatal(err)
	}
	in := <-b.in
	rowsOf(t, w, clk)
	go func() { _, _ = circ.pipe.Write(make([]byte, 300_000)) }()
	got := make(chan struct{})
	go func() { readN(t, in.Stream, 300_000); close(got) }()
	advanceUntil(t, clk, 500*time.Millisecond, 100, func() bool {
		select {
		case <-got:
			return true
		default:
			return false
		}
	})
	rows := rowsOf(t, w, clk)
	if len(rows) != 1 || rows[0].PacedMsAB < 1000 {
		t.Fatalf("300 kB at 100 kB/s with a second's burst waited about two seconds: %+v", rows)
	}
}

func TestMetricsCountWhatEndedACircuitAndWhatADatagramLost(t *testing.T) {
	clk := newFakeClock(dayStart(testDay))
	w := newWorld(t, ServerConfig{Clock: clk, Limits: Limits{PerPeerDay: 3000, Idle: 24 * time.Hour}})
	a, b := w.join(newTNode(t), "10.0.0.1", true), w.join(newTNode(t), "10.0.0.2", true)
	circ, err := a.dial(b)
	if err != nil {
		t.Fatal(err)
	}
	<-b.in
	_, _ = circ.pipe.Write(make([]byte, 4000)) // over the day's budget
	waitFor(t, func() bool { return w.srv.ActiveCircuits() == 0 })
	if got := w.srv.Stats().KillsDay.Load(); got != 1 {
		t.Fatalf("killed for the day's budget: %d", got)
	}

	w.srv.HandleDatagram(w.peerOf(a), nil)                   // not a frame
	w.srv.HandleDatagram(w.peerOf(a), []byte{0x3f, 1, 2, 3}) // a circuit that is not there
	st := w.srv.Stats()
	if st.DgramBadFrame.Load() != 1 || st.DgramNoCircuit.Load() != 1 || st.DatagramsDropped.Load() != 2 {
		t.Fatalf("by reason: bad frame %d, no circuit %d, all %d", st.DgramBadFrame.Load(), st.DgramNoCircuit.Load(), st.DatagramsDropped.Load())
	}
}

func TestMetricsTellTheNodesOwnWindow(t *testing.T) {
	clk := newFakeClock(time.Now())
	p := &fakeProbe{cpu: 10 * time.Second, rcv: 3, snd: 1, cpuOK: true, udp: true}
	w := newWorld(t, ServerConfig{Clock: clk, Probe: p})
	w.srv.MetricsTick(clk.Now())
	clk.Advance(5 * time.Second)
	p.cpu, p.rcv, p.snd = 12*time.Second, 10, 1
	rep := w.srv.MetricsTick(clk.Now())
	if rep.CPUPct == nil || *rep.CPUPct < 39.9 || *rep.CPUPct > 40.1 {
		t.Fatalf("2 s of 5: %v", rep.CPUPct)
	}
	if rep.RcvbufErrors == nil || *rep.RcvbufErrors != 7 || rep.SndbufErrors == nil || *rep.SndbufErrors != 0 {
		t.Fatalf("udp errors in the window: %v %v", rep.RcvbufErrors, rep.SndbufErrors)
	}
	p.cpuOK, p.udp = false, false
	clk.Advance(5 * time.Second)
	if rep = w.srv.MetricsTick(clk.Now()); rep.CPUPct != nil || rep.RcvbufErrors != nil {
		t.Fatal("what the machine does not tell is left out, not 0")
	}
}

func TestMetricsLineHasNoNumberOfTheCircuit(t *testing.T) {
	clk := newFakeClock(time.Now())
	w := newWorld(t, ServerConfig{Clock: clk, Limits: Limits{Idle: 24 * time.Hour}})
	a, b := w.join(newTNode(t), "10.0.0.1", true), w.join(newTNode(t), "10.0.0.2", true)
	circ, err := a.dial(b)
	if err != nil {
		t.Fatal(err)
	}
	in := <-b.in
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, nil))
	w.srv.LogMetrics(log, clk.Now())
	go func() { _, _ = circ.pipe.Write(make([]byte, 1_000_000)) }()
	readN(t, in.Stream, 1_000_000)
	clk.Advance(5 * time.Second)
	w.srv.LogMetrics(log, clk.Now())
	line := out.String()
	for _, want := range []string{`msg="Relay circuit"`, "in_kbps_ab=", "out_kbps_ab=", "blocked_ms_ab=", "paced_ms_ab=", "pending_bytes_ab=", "mark="} {
		if !strings.Contains(line, want) {
			t.Fatalf("no %s in %q", want, line)
		}
	}
	if strings.Contains(line, fmt.Sprint(circ.cid)) {
		t.Fatalf("the circuit's number is in %q", line)
	}
}

// A circuit that carries next to nothing but hangs (a write stuck at the far end) is told: the
// exception to the 100 kbit/s floor. One that is only quiet is not.
func TestMetricsTellAHungCircuitThatCarriesNextToNothing(t *testing.T) {
	clk := newFakeClock(time.Now())
	w := newWorld(t, ServerConfig{Clock: clk, Limits: Limits{Idle: 24 * time.Hour}})
	a, b := w.join(newTNode(t), "10.0.0.1", true), w.join(newTNode(t), "10.0.0.2", true)
	hung, err := a.dial(b)
	if err != nil {
		t.Fatal(err)
	}
	<-b.in // nobody reads the far end
	quiet, err := a.dial(b)
	if err != nil {
		t.Fatal(err)
	}
	inQuiet := <-b.in
	rowsOf(t, w, clk)
	go func() { _, _ = hung.pipe.Write(make([]byte, 6_000_000)) }()
	_, _ = quiet.pipe.Write(make([]byte, 100))
	readN(t, inQuiet.Stream, 100)
	waitFor(t, func() bool {
		clk.Advance(1000 * time.Second) // what got in is a few kbit/s over such a window
		rows := rowsOf(t, w, clk)
		if len(rows) != 1 {
			return false
		}
		r := rows[0]
		if max(r.InKbpsAB, r.InKbpsBA) > metricsMinKbps {
			t.Fatalf("the exception is for a circuit under the floor: %+v", r)
		}
		return r.PendingBytesAB > 0
	})
}

// What a circuit is called in a log says nothing of its number: not its hex, not a half of it.
func TestCircuitMarkIsNotTheNumberOrAPartOfIt(t *testing.T) {
	seen := map[string]uint64{}
	for _, cid := range []uint64{1, 2, 255, 0xdeadbeef, 1<<40 + 7, 0x0102030405060708} {
		m := circuitMark(cid)
		if len(m) != 8 {
			t.Fatalf("mark %q", m)
		}
		for _, bad := range []string{
			fmt.Sprintf("%016x", cid), fmt.Sprintf("%08x", uint32(cid)), fmt.Sprintf("%08x", uint32(cid>>32)),
			fmt.Sprintf("%016x", cid)[:8], fmt.Sprintf("%016x", cid)[8:], fmt.Sprintf("%08x", uint32(cid>>16)),
		} {
			if m == bad {
				t.Fatalf("the mark of %d is its own hex %s", cid, bad)
			}
		}
		if other, dup := seen[m]; dup {
			t.Fatalf("circuits %d and %d share the mark %s", cid, other, m)
		}
		seen[m] = cid
		if circuitMark(cid) != m {
			t.Fatal("a circuit's mark changes")
		}
	}
}

// The waiting of finished writes counts: a write that was stuck and then went through is blocked
// time, not only one still stuck when the tick looks.
func TestMetricsCountTheWaitOfAWriteThatFinished(t *testing.T) {
	clk := newFakeClock(time.Now())
	w := newWorld(t, ServerConfig{Clock: clk, Limits: Limits{Idle: 24 * time.Hour}})
	a, b := w.join(newTNode(t), "10.0.0.1", true), w.join(newTNode(t), "10.0.0.2", true)
	circ, err := a.dial(b)
	if err != nil {
		t.Fatal(err)
	}
	in := <-b.in
	rowsOf(t, w, clk)
	go func() { _, _ = circ.pipe.Write(make([]byte, 3_000_000)) }()
	time.Sleep(300 * time.Millisecond) // the far end is not reading yet
	readN(t, in.Stream, 3_000_000)
	time.Sleep(100 * time.Millisecond) // the last write returns
	clk.Advance(5 * time.Second)
	rows := rowsOf(t, w, clk)
	if len(rows) != 1 || rows[0].BlockedMsAB < 150 {
		t.Fatalf("a write that waited 300 ms for the far end: %+v", rows)
	}
}
