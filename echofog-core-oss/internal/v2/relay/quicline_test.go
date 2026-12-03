package relay

import (
	"context"
	"crypto/tls"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mrand "math/rand/v2"

	quic "github.com/apernet/quic-go"

	"github.com/echofog/echofog-core/internal/v2/carrier/quicx"
	"github.com/echofog/echofog-core/internal/v2/mux"
)

// An emulated line for the legs of a relayed path: a one-way delay, a rate with a drop-tail queue and
// random loss, on real QUIC connections over loopback UDP (the carrier the nodes use to reach a relay).
type qline struct {
	rate  float64 // bytes per second
	delay time.Duration
	loss  float64
	limit time.Duration
	// cutUntil, shared by the lines of a world, is the Unix nanosecond until which every line drops all.
	cutUntil *atomic.Int64

	mu   sync.Mutex
	free time.Time
	rnd  *mrand.Rand
}

func newQLine(mbps float64, delay time.Duration, loss float64, seed uint64, cut *atomic.Int64) *qline {
	return &qline{rate: mbps * 1e6 / 8, delay: delay, loss: loss, limit: 2*delay + 20*time.Millisecond, cutUntil: cut,
		rnd: mrand.New(mrand.NewPCG(seed, seed+1))}
}

func (l *qline) admit(n int) (time.Time, bool) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.free.Before(now) {
		l.free = now
	}
	if l.free.Sub(now) > l.limit || l.rnd.Float64() < l.loss || (l.cutUntil != nil && now.UnixNano() < l.cutUntil.Load()) {
		return time.Time{}, false
	}
	l.free = l.free.Add(time.Duration(float64(n) / l.rate * float64(time.Second)))
	return l.free.Add(l.delay), true
}

type qshaped struct {
	net.PacketConn
	l    *qline
	line chan qpkt
	done chan struct{}
	once sync.Once
}

type qpkt struct {
	b    []byte
	addr net.Addr
	at   time.Time
}

func qshape(c net.PacketConn, l *qline) *qshaped {
	s := &qshaped{PacketConn: c, l: l, line: make(chan qpkt, 1<<16), done: make(chan struct{})}
	go func() {
		for {
			select {
			case p := <-s.line:
				if d := time.Until(p.at); d > 0 {
					time.Sleep(d)
				}
				_, _ = s.PacketConn.WriteTo(p.b, p.addr)
			case <-s.done:
				return
			}
		}
	}()
	return s
}

func (s *qshaped) Close() error {
	s.once.Do(func() { close(s.done) })
	return s.PacketConn.Close()
}

func (s *qshaped) WriteTo(p []byte, addr net.Addr) (int, error) {
	if at, ok := s.l.admit(len(p)); ok {
		select {
		case s.line <- qpkt{append([]byte(nil), p...), addr, at}:
		default:
		}
	}
	return len(p), nil
}

// quicLegs makes the legs of a world real QUIC connections over lines of the given one-way delay and
// loss (each leg both ways), as the reality2 and noise3 carriers are.
func quicLegs(t *testing.T, mbps float64, delay time.Duration, loss float64, cut *atomic.Int64) func(ip string) (mux.Carrier, mux.Carrier) {
	var seed uint64 = 100
	return func(string) (mux.Carrier, mux.Carrier) {
		t.Helper()
		seed += 2
		clientTLS, serverTLS, err := quicx.Noise3TLSConfig()
		if err != nil {
			t.Fatal(err)
		}
		conf, err := quicx.Noise3QUICConfig(0)
		if err != nil {
			t.Fatal(err)
		}
		sc, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		srv := &quic.Transport{Conn: qshape(sc, newQLine(mbps, delay, loss, seed, cut))}
		t.Cleanup(func() { _ = srv.Close() })
		ln, err := srv.Listen(serverTLS, conf.Clone())
		if err != nil {
			t.Fatal(err)
		}
		cc, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		cli := &quic.Transport{Conn: qshape(cc, newQLine(mbps, delay, loss, seed+1, cut))}
		t.Cleanup(func() { _ = cli.Close() })
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		type res struct {
			c   *quic.Conn
			err error
		}
		ch := make(chan res, 1)
		go func() {
			c, err := ln.Accept(ctx)
			ch <- res{c, err}
		}()
		cconn, err := cli.Dial(ctx, sc.LocalAddr(), clientTLS.Clone(), conf.Clone())
		if err != nil {
			t.Fatalf("dial a leg: %v", err)
		}
		r := <-ch
		if r.err != nil {
			t.Fatalf("accept a leg: %v", r.err)
		}
		t.Cleanup(func() { _ = cconn.CloseWithError(0, ""); _ = r.c.CloseWithError(0, "") })
		return quicx.WrapNoise3(cconn, true), quicx.WrapNoise3(r.c, false)
	}
}

var _ = tls.VersionTLS13
