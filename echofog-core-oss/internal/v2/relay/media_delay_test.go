package relay

import (
	"context"
	"encoding/binary"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// STREAM-RELAY-DG-1: the media of a relayed session through a real relay, over real QUIC legs on an
// emulated line (one-way 25 ms on each of the two legs, so RTT 100 ms, random loss). The same stamped
// datagrams of the end-to-end session go once on a stream circuit and once on a datagram circuit.

type mediaRun struct {
	p95, max  time.Duration
	delivered int
	sent      int
}

// scenario is the line the media crosses.
type scenario struct {
	loss     float64
	mbps     float64 // offered
	lineMbps float64
	outage   time.Duration // all packets of both legs are lost for this long, once, at 5 s
}

func relayedMedia(t *testing.T, viaDatagrams bool, sc scenario) mediaRun {
	t.Helper()
	const (
		size = 1000
		warm = 3 * time.Second
		run  = 9 * time.Second
	)
	w := newWorld(t, ServerConfig{})
	var cut atomic.Int64
	w.legs = quicLegs(t, sc.lineMbps, 25*time.Millisecond, sc.loss, &cut)
	a, b := w.join(newTNode(t), "10.0.0.1", true), w.join(newTNode(t), "10.0.0.2", true)
	ctx := w.ctx

	var aEst, bEst *session.Established
	if viaDatagrams {
		da, err := DialDatagram(ctx, a.open, a.hub, func(typ uint64, p []byte) error { return a.toR.SendDatagram(typ, p) }, w.rNode, b.node, ConnectOptions{})
		if err != nil {
			t.Fatal(err)
		}
		inD := <-b.in
		circ, err := a.dial(b)
		if err != nil {
			t.Fatal(err)
		}
		inS := <-b.in
		circ.AttachDatagrams(da)
		inS.Stream.AttachDatagrams(inD.Datagram)
		binder := mux.NewBinder()
		accepted := make(chan *session.Established, 1)
		go func() {
			est, err := session.Accept(ctx, &oneListener{c: inS.Stream}, session.AcceptConfig{
				Local: b.n.local(true), Kind: mux.PathRelay, Binder: binder})
			if err != nil {
				t.Error(err)
			}
			accepted <- est
		}()
		aEst, err = session.Dial(ctx, b.n.verified(), carrier.Attempt{Kind: carrier.AttemptCarrier}, a.n.local(false),
			session.WithCarrier(circ), session.WithPathKind(mux.PathRelay))
		if err != nil {
			t.Fatal(err)
		}
		bEst = <-accepted
		t.Cleanup(func() { _ = aEst.Session.Close(); _ = bEst.Session.Close() })
	} else {
		aEst, bEst, _ = w.relayedSession(a, b)
	}

	var mu sync.Mutex
	var ages []time.Duration
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	start := time.Now()
	go func() {
		for {
			d, err := bEst.Session.ReceiveDatagram(rctx)
			if err != nil {
				return
			}
			if len(d.Payload) >= 8 && time.Since(start) > warm {
				age := time.Since(time.Unix(0, int64(binary.BigEndian.Uint64(d.Payload))))
				mu.Lock()
				ages = append(ages, age)
				mu.Unlock()
			}
		}
	}()
	interval := time.Duration(float64(size*8) / (sc.mbps * 1e6) * float64(time.Second))
	sent := 0
	measured := 0
	cutDone := sc.outage == 0
	for time.Since(start) < run {
		if !cutDone && time.Since(start) > 5*time.Second {
			cut.Store(time.Now().Add(sc.outage).UnixNano())
			cutDone = true
		}
		for time.Duration(sent)*interval <= time.Since(start) {
			b := make([]byte, size)
			binary.BigEndian.PutUint64(b, uint64(time.Now().UnixNano()))
			_ = aEst.Session.SendDatagram(frame.DgramCallVideo, b)
			if time.Since(start) > warm {
				measured++
			}
			sent++
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	out := mediaRun{delivered: len(ages), sent: measured}
	if len(ages) > 0 {
		s := append([]time.Duration(nil), ages...)
		sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
		out.p95, out.max = s[len(s)*95/100], s[len(s)-1]
	}
	return out
}

// What a stream circuit costs a call: on a line a little narrower than the media (0.8 of the offered
// rate, with 1 % loss on top), the reliable circuit queues the media for more than a second, as the
// field logs show; the datagram circuit keeps its age under 300 ms and loses what does not fit. On a
// wide line the loss alone costs the stream a retransmission (about 140 ms against 52 ms at 1 %):
// the queue, not the loss, is what grows into seconds.
func TestRelayedMediaOnANarrowLineQueuesInAStreamNotInDatagrams(t *testing.T) {
	if testing.Short() {
		t.Skip("real QUIC legs on an emulated line, ten seconds a case")
	}
	sc := scenario{loss: 0.01, mbps: 8, lineMbps: 6.4}
	for _, dg := range []bool{false, true} {
		name := "stream circuit"
		if dg {
			name = "datagram circuit"
		}
		t.Run(name, func(t *testing.T) {
			r := relayedMedia(t, dg, sc)
			t.Logf("%s: p95 age %v, max %v, delivered %d of %d", name, r.p95, r.max, r.delivered, r.sent)
			if r.delivered == 0 {
				t.Fatal("nothing arrived")
			}
			if dg && r.p95 > 300*time.Millisecond {
				t.Fatalf("the datagram circuit kept the media %v at p95, want at most 300 ms", r.p95)
			}
			if !dg && r.p95 <= time.Second {
				t.Fatalf("the stream circuit kept the media %v at p95: the claim is more than 1 s on a line narrower than the media", r.p95)
			}
		})
	}
}
