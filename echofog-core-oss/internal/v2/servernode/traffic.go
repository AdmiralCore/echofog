package servernode

import (
	"context"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/ratelimit"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/ws2"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// Traffic is the byte counter of the node: everything since it started and the part of the last
// UTC day. It counts carrier bytes (encrypted), which is what the operator pays for.
type Traffic struct {
	In     uint64
	Out    uint64
	DayIn  uint64
	DayOut uint64
}

// trafficMeter counts bytes and rolls the day counter at the UTC date boundary. It is cheap on the
// hot path: two atomic adds per read or write.
type trafficMeter struct {
	in, out       atomic.Uint64
	dayIn, dayOut atomic.Uint64
	mu            sync.Mutex
	day           string
	now           func() time.Time
}

func newTrafficMeter() *trafficMeter {
	return &trafficMeter{now: time.Now}
}

func (m *trafficMeter) add(in, out int) {
	if in > 0 {
		m.in.Add(uint64(in))
	}
	if out > 0 {
		m.out.Add(uint64(out))
	}
	today := m.now().UTC().Format("2006-01-02")
	m.mu.Lock()
	if m.day != today {
		m.day = today
		m.dayIn.Store(0)
		m.dayOut.Store(0)
	}
	m.mu.Unlock()
	if in > 0 {
		m.dayIn.Add(uint64(in))
	}
	if out > 0 {
		m.dayOut.Add(uint64(out))
	}
}

func (m *trafficMeter) snapshot() Traffic {
	return Traffic{In: m.in.Load(), Out: m.out.Load(), DayIn: m.dayIn.Load(), DayOut: m.dayOut.Load()}
}

// gate is the server-side limit of the carriers: at most max live carriers and one shared
// bandwidth bucket (T12.4f). A zero max or rate means no limit.
type gate struct {
	meter *trafficMeter
	log   *slog.Logger
	mu    sync.Mutex
	max   int
	live  int
	bw    *ratelimit.Bucket
	rate  float64
}

func newGate(l *LimitsSpec, meter *trafficMeter, log *slog.Logger) *gate {
	g := &gate{meter: meter, log: log}
	if l != nil {
		g.max = l.Sessions
		if l.BandwidthMbps > 0 {
			g.rate = float64(l.BandwidthMbps) * 1e6 / 8
			g.bw = ratelimit.NewBucket(g.rate, maxFloat(g.rate/4, 64<<10))
		}
	}
	return g
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func (g *gate) acquire() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.max > 0 && g.live >= g.max {
		if g.log != nil {
			g.log.Debug("node: incoming session refused", "class", node.IncomingRateLimit)
		}
		return false
	}
	g.live++
	return true
}

func (g *gate) release() {
	g.mu.Lock()
	if g.live > 0 {
		g.live--
	}
	g.mu.Unlock()
}

// wait spends n bytes of the shared bandwidth and sleeps as long as the bucket says, with a cap so
// one huge chunk does not stall a session for minutes.
func (g *gate) wait(n int) {
	if g.bw == nil || n <= 0 {
		return
	}
	if d := g.bw.Wait(float64(n)); d > 0 {
		if d > 5*time.Second {
			d = 5 * time.Second
		}
		time.Sleep(d)
	}
}

// countingSource wraps a ListenerSource so every carrier it accepts is counted and limited.
type countingSource struct {
	src  node.ListenerSource
	gate *gate
}

func (s countingSource) Listen(ctx context.Context) (carrier.Listener, error) {
	l, err := s.src.Listen(ctx)
	if err != nil {
		return nil, err
	}
	return &countingListener{Listener: l, gate: s.gate, noRemote: behindProxy(s.src)}, nil
}

type countingListener struct {
	carrier.Listener
	gate     *gate
	noRemote bool // see behindProxy
}

// behindProxy says whether every carrier of a source comes from a proxy in front of it, so that its
// address is not the caller's: ws2 sits behind a CDN (D37), and without the header that names the
// client the listener knows the CDN's address only. Reporting it would hand it to the caller as its
// own, send it to the other end of a circuit and count every caller under it. With the header set,
// the listener says it of each connection (ws2.ProxyAddr).
func behindProxy(src node.ListenerSource) bool {
	w, ok := src.(node.WS2Listener)
	return ok && w.ClientIPHeader == ""
}

// wrapAccess wraps a listener the access manager builds (its invitations); a failure passes through.
func wrapAccess(src node.ListenerSource, l carrier.Listener, err error, g *gate) (carrier.Listener, error) {
	if err != nil {
		return nil, err
	}
	return &countingListener{Listener: l, gate: g, noRemote: behindProxy(src)}, nil
}

func (l *countingListener) Accept(ctx context.Context) (mux.Carrier, error) {
	for {
		c, err := l.Listener.Accept(ctx)
		if err != nil {
			return nil, err
		}
		if !l.gate.acquire() {
			_ = c.Close()
			continue
		}
		return &countingCarrier{Carrier: c, gate: l.gate, noRemote: l.noRemote}, nil
	}
}

type countingCarrier struct {
	mux.Carrier
	gate     *gate
	noRemote bool
	once     sync.Once
}

func (c *countingCarrier) done() { c.once.Do(c.gate.release) }

// RemoteAddr is that of the wrapped carrier: the runtime reports it to the caller as its observed
// address and a relay sends it as PEER_ADDR; a wrapper that hides it leaves both empty.
func (c *countingCarrier) RemoteAddr() net.Addr {
	if r, ok := c.Carrier.(interface{ RemoteAddr() net.Addr }); ok && !c.noRemote {
		if _, proxy := r.RemoteAddr().(ws2.ProxyAddr); proxy {
			return nil
		}
		return r.RemoteAddr()
	}
	return nil
}

func (c *countingCarrier) Close() error {
	c.done()
	return c.Carrier.Close()
}

func (c *countingCarrier) Done() <-chan struct{} {
	d := c.Carrier.Done()
	go func() {
		<-d
		c.done()
	}()
	return d
}

func (c *countingCarrier) OpenStream(ctx context.Context) (mux.RawStream, error) {
	s, err := c.Carrier.OpenStream(ctx)
	if err != nil {
		return nil, err
	}
	return &countingStream{RawStream: s, gate: c.gate}, nil
}

func (c *countingCarrier) AcceptStream(ctx context.Context) (mux.RawStream, error) {
	s, err := c.Carrier.AcceptStream(ctx)
	if err != nil {
		return nil, err
	}
	return &countingStream{RawStream: s, gate: c.gate}, nil
}

func (c *countingCarrier) SendDatagram(b []byte) error {
	c.gate.wait(len(b))
	err := c.Carrier.SendDatagram(b)
	if err == nil {
		c.gate.meter.add(0, len(b))
	}
	return err
}

func (c *countingCarrier) ReceiveDatagram(ctx context.Context) ([]byte, error) {
	b, err := c.Carrier.ReceiveDatagram(ctx)
	if err == nil {
		c.gate.meter.add(len(b), 0)
	}
	return b, err
}

type countingStream struct {
	mux.RawStream
	gate *gate
}

func (s *countingStream) Read(p []byte) (int, error) {
	n, err := s.RawStream.Read(p)
	s.gate.meter.add(n, 0)
	if n > 0 {
		s.gate.wait(n)
	}
	return n, err
}

func (s *countingStream) Write(p []byte) (int, error) {
	s.gate.wait(len(p))
	n, err := s.RawStream.Write(p)
	s.gate.meter.add(0, n)
	return n, err
}

// DatagramLoss forwards what the wrapped carrier lost (mux.DatagramLossCounter).
func (c *countingCarrier) DatagramLoss() mux.DatagramLoss { return mux.LossOf(c.Carrier) }

func (c *countingCarrier) OfferMedia(n int) { mux.OfferMedia(c.Carrier, n) }

// CarrierName forwards the wrapped carrier's name (mux.CarrierNamer).
func (c *countingCarrier) CarrierName() string { return mux.CarrierNameOf(c.Carrier) }

// CarrierStats forwards what the wrapped carrier knows (mux.CarrierStatser).
func (c *countingCarrier) CarrierStats() (mux.CarrierStats, bool) {
	return mux.CarrierStatsOf(c.Carrier)
}
