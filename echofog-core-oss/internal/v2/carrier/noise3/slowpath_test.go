package noise3

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/noise3/packet"
)

// SURV-15: a noise3 dial over a slow, lossy path (netem: delay each way and loss), simulated by a relay
// of real UDP sockets, without the lab.

// slowRelay forwards datagrams between one client and the listener, delaying each by `oneWay`
// and dropping a fraction `loss` of them in both directions. Order is kept (a FIFO per direction).
type slowRelay struct {
	conn   *net.UDPConn
	server *net.UDPAddr
	oneWay time.Duration
	loss   float64
	rng    *rand.Rand
	mu     sync.Mutex
	client *net.UDPAddr
	up     *net.UDPConn
	sent   int
	done   chan struct{}
	lost   int
}

type delayed struct {
	at time.Time
	b  []byte
}

func newSlowRelay(t *testing.T, server net.Addr, oneWay time.Duration, loss float64, seed uint64) *slowRelay {
	t.Helper()
	c, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	r := &slowRelay{conn: c, server: server.(*net.UDPAddr), oneWay: oneWay, loss: loss, rng: rand.New(rand.NewPCG(seed, 7)), done: make(chan struct{})}
	t.Cleanup(func() { close(r.done); c.Close() })
	go r.run()
	return r
}

func (r *slowRelay) addr() *net.UDPAddr { return r.conn.LocalAddr().(*net.UDPAddr) }

func (r *slowRelay) drop() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent++
	if r.loss > 0 && r.rng.Float64() < r.loss {
		r.lost++
		return true
	}
	return false
}

// pipe delivers queued datagrams in order, each no earlier than its time.
func pipe(q <-chan delayed, done <-chan struct{}, send func([]byte)) {
	for {
		select {
		case <-done:
			return
		case d := <-q:
			if w := time.Until(d.at); w > 0 {
				time.Sleep(w)
			}
			send(d.b)
		}
	}
}

func (r *slowRelay) run() {
	up := make(chan delayed, 4096)
	down := make(chan delayed, 4096)
	buf := make([]byte, 4096)
	for {
		n, from, err := r.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		r.mu.Lock()
		if r.up == nil {
			u, err := net.DialUDP("udp", nil, r.server)
			if err != nil {
				r.mu.Unlock()
				return
			}
			r.up, r.client = u, from
			go pipe(up, r.done, func(b []byte) { _, _ = u.Write(b) })
			go pipe(down, r.done, func(b []byte) { _, _ = r.conn.WriteToUDP(b, r.client) })
			go func() {
				b := make([]byte, 4096)
				for {
					m, err := u.Read(b)
					if err != nil {
						return
					}
					if r.drop() {
						continue
					}
					select {
					case down <- delayed{time.Now().Add(r.oneWay), append([]byte(nil), b[:m]...)}:
					case <-r.done:
						return
					}
				}
			}()
		}
		r.mu.Unlock()
		if r.drop() {
			continue
		}
		select {
		case up <- delayed{time.Now().Add(r.oneWay), append([]byte(nil), buf[:n]...)}:
		case <-r.done:
			return
		}
	}
}

// dialSlow dials a fresh listener through a slow relay with the given context limit and returns how
// long the dial took and its error.
func dialSlow(t *testing.T, oneWay time.Duration, loss float64, seed uint64, limit time.Duration) (time.Duration, error) {
	t.Helper()
	mk, pub := newMaskKey(t, time.Now())
	l, err := Listen("127.0.0.1:0", ListenerConfig{Keys: []MaskKey{mk}, Profile: mustProfile(t)})
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	rl := newSlowRelay(t, l.Addr(), oneWay, loss, seed)
	addr := noise3Addr(t, l, 1)
	addr.Port = uint32(rl.addr().Port)
	ctx, cancel := context.WithTimeout(t.Context(), limit)
	defer cancel()
	go func() {
		if s, err := l.Accept(t.Context()); err == nil {
			t.Cleanup(func() { _ = s.Close() })
		}
	}()
	start := time.Now()
	c, err := NewDialer(DialerConfig{}).Dial(ctx, carrier.DialRequest{Card: cardWith(t, pub), Addr: addr})
	took := time.Since(start)
	if err == nil {
		t.Cleanup(func() { _ = c.Close() })
	}
	return took, err
}

// firstAnswer is what a responder that has not heard from the dialer sends: its nonce and a data packet.
func firstAnswer(t *testing.T, keys packet.Keys, n uint64) []byte {
	t.Helper()
	nonce := [packet.NonceLen]byte{1, 2, 3}
	data, err := keys.Data(nonce)
	if err != nil {
		t.Fatal(err)
	}
	dg, err := packet.SealData(data.KR2I, data.HPR2I, n, []byte("server flight"), 0)
	if err != nil {
		t.Fatal(err)
	}
	return append(nonce[:], dg...)
}

// Before the first answer every retransmission of the inner QUIC is a fresh Init with fresh keys, and the
// responder answers with the keys of the FIRST one. The set of the first Init must not be evicted.
func TestFirstInitKeysSurviveRetransmissionsBeforeTheAnswer(t *testing.T) {
	clock := &fakeClock{t: time.Unix(50_000, 0)}
	maskPub, _ := maskPublic([32]byte{1, 2, 3})
	pc := newFakePC()
	c := newUnitDialConn(t, clock, maskPub, func(context.Context) (net.PacketConn, net.Addr, error) { return pc, flowAddr{id: 3}, nil })
	t.Cleanup(func() { _ = c.Close() })
	if err := c.start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.write(make([]byte, 700)); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	wantFirst := c.sets[0]
	c.mu.Unlock()
	for i := 0; i < 6; i++ { // a slow path: the initial flight and several probes before any answer
		if _, err := c.write(make([]byte, 700)); err != nil {
			t.Fatal(err)
		}
	}
	c.handle(firstAnswer(t, wantFirst, 0), clock.Now())
	c.mu.Lock()
	adopted := c.adopted != nil
	c.mu.Unlock()
	if !adopted {
		t.Fatal("the answer under the keys of the first Init was not recognised: its key set was evicted")
	}
}

// The inner QUIC may fill a packet up to its configured limit; before the first answer that packet
// travels as an Init, which is 71 bytes longer than a data packet's header and padding allow.
func TestInnerPacketAtTheQUICLimitFitsAnInitBeforeTheAnswer(t *testing.T) {
	clock := &fakeClock{t: time.Unix(50_000, 0)}
	maskPub, _ := maskPublic([32]byte{1, 2, 3})
	pc := newFakePC()
	c := newUnitDialConn(t, clock, maskPub, func(context.Context) (net.PacketConn, net.Addr, error) { return pc, flowAddr{id: 3}, nil })
	t.Cleanup(func() { _ = c.Close() })
	if err := c.start(context.Background()); err != nil {
		t.Fatal(err)
	}
	prof := mustProfile(t)
	cfg, err := innerQUICConfig(nil, maxPadding(prof), l0MaxDatagram(0), 900)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.write(make([]byte, int(cfg.MaxUDPPayloadSize))); err != nil {
		t.Fatalf("a full inner packet before the first answer: %v", err)
	}
}

// The dialer reports the measured round trip (first Init out ??? first authenticated answer) exactly once.
func TestDialConnReportsTheMeasuredRTTOnce(t *testing.T) {
	clock := &fakeClock{t: time.Unix(50_000, 0)}
	maskPub, _ := maskPublic([32]byte{1, 2, 3})
	pc := newFakePC()
	c := newUnitDialConn(t, clock, maskPub, func(context.Context) (net.PacketConn, net.Addr, error) { return pc, flowAddr{id: 3}, nil })
	t.Cleanup(func() { _ = c.Close() })
	got := make(chan time.Duration, 4)
	c.onRTT = func(d time.Duration) { got <- d }
	if err := c.start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.write(make([]byte, 700)); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	k := c.sets[0]
	c.mu.Unlock()
	clock.Advance(600 * time.Millisecond)
	for i, n := range []uint64{0, 1} { // the second answer must not report again
		c.handle(firstAnswer(t, k, n), clock.Now())
		if i == 0 {
			select {
			case d := <-got:
				if d != 600*time.Millisecond {
					t.Fatalf("reported RTT = %v, want 600ms", d)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("OnRTT was not called on the first authenticated answer")
			}
		}
	}
	select {
	case d := <-got:
		t.Fatalf("OnRTT called a second time (%v)", d)
	case <-time.After(200 * time.Millisecond):
	}
}

// SURV-15 core: 300 ms one way (RTT 600 ms), no loss, limit 5 s. Every attempt must connect.
func TestDialOverSlowPathNoLoss(t *testing.T) {
	for i := 0; i < 6; i++ {
		t.Run(fmt.Sprintf("try%d", i), func(t *testing.T) {
			t.Parallel()
			took, err := dialSlow(t, 300*time.Millisecond, 0, uint64(i+1), 5*time.Second)
			if err != nil {
				t.Fatalf("dial after %v: %v", took, err)
			}
		})
	}
}

// A lossy slow path (20 % each way, 300 ms one way) is slower, not dead: most dials connect within the
// 10 s of the test context (the measured round trip itself allows 4.8 s). A handshake that loses a whole flight waits for QUIC's own
// retransmission, so the check is a share, not all.
func TestDialOverSlowLossyPath(t *testing.T) {
	const tries = 12
	var mu sync.Mutex
	ok := 0
	t.Run("tries", func(t *testing.T) {
		for i := 0; i < tries; i++ {
			t.Run(fmt.Sprintf("try%d", i), func(t *testing.T) {
				t.Parallel()
				if _, err := dialSlow(t, 300*time.Millisecond, 0.2, uint64(i+100), 10*time.Second); err == nil {
					mu.Lock()
					ok++
					mu.Unlock()
				}
			})
		}
	})
	if ok < 6 {
		t.Fatalf("%d of %d dials connected over a 20%% lossy path with 600 ms round trip, want at least 6", ok, tries)
	}
}
