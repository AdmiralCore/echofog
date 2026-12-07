package noise3

import (
	"context"
	mrand "math/rand/v2"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/noise3/packet"
)

// tap forwards datagrams between one client and the server and keeps what the client sent.
type tap struct {
	conn *net.UDPConn
	mu   sync.Mutex
	sent [][]byte
}

func newTap(t *testing.T, server *net.UDPAddr) *tap {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	p := &tap{conn: conn}
	go func() {
		buf := make([]byte, 2048)
		var client *net.UDPAddr
		for {
			n, from, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			if from.Port == server.Port {
				_, _ = conn.WriteToUDP(buf[:n], client)
				continue
			}
			client = from
			p.mu.Lock()
			p.sent = append(p.sent, append([]byte(nil), buf[:n]...))
			p.mu.Unlock()
			_, _ = conn.WriteToUDP(buf[:n], server)
		}
	}()
	return p
}

// replayTo sends the recorded datagrams from a new socket and says whether anything came back.
func (p *tap) replayTo(t *testing.T, to *net.UDPAddr) bool {
	t.Helper()
	conn, err := net.DialUDP("udp", nil, to)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	p.mu.Lock()
	sent := append([][]byte(nil), p.sent...)
	p.mu.Unlock()
	for _, d := range sent {
		if _, err := conn.Write(d); err != nil {
			t.Fatal(err)
		}
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, err = conn.Read(make([]byte, 2048))
	return err == nil
}

// The keys of the answers of a listener come from the first datagram of the dialer and the masking key alone,
// and their packet numbers start at 0: a second flow made from the same first datagram repeats (key, nonce).
// So an Init one listener of a node has taken is taken by none of its listeners (wire.md §2.5 step 5).
func TestReplayedInitIsRefusedByEveryListenerOfTheNode(t *testing.T) {
	mk, pub := newMaskKey(t, time.Now())
	kv := newMapKV()
	listen := func() *Listener {
		l, err := Listen("127.0.0.1:0", ListenerConfig{Keys: []MaskKey{mk}, KV: kv, Profile: mustProfile(t),
			Rand: mrand.New(mrand.NewPCG(1, 2))})
		if err != nil {
			t.Fatalf("Listen: %v", err)
		}
		t.Cleanup(func() { _ = l.Close() })
		return l
	}
	a, b := listen(), listen()
	p := newTap(t, a.Addr().(*net.UDPAddr))
	addr := noise3Addr(t, a, 1)
	addr.Port = uint32(p.conn.LocalAddr().(*net.UDPAddr).Port)

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	go func() {
		if c, err := a.Accept(ctx); err == nil {
			t.Cleanup(func() { _ = c.Close() })
		}
	}()
	c, err := newClient(t).Dial(ctx, carrier.DialRequest{Card: cardWith(t, pub), Addr: addr})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })

	if p.replayTo(t, a.Addr().(*net.UDPAddr)) {
		t.Fatal("the listener that took the Init answered its replay")
	}
	if p.replayTo(t, b.Addr().(*net.UDPAddr)) {
		t.Fatal("another listener with the same masking key answered the replayed Init")
	}
}

// A node that comes back with an older filter (killed before the filter was written, a store restored from a copy)
// takes no Init made before it started, so what was recorded before the restart opens no second flow. A new dial
// is taken as usual.
func TestInitMadeBeforeTheRestartIsRefused(t *testing.T) {
	mk, pub := newMaskKey(t, time.Now())
	listen := func() *Listener {
		l, err := Listen("127.0.0.1:0", ListenerConfig{Keys: []MaskKey{mk}, KV: newMapKV(), Profile: mustProfile(t),
			Rand: mrand.New(mrand.NewPCG(1, 2))})
		if err != nil {
			t.Fatalf("Listen: %v", err)
		}
		t.Cleanup(func() { _ = l.Close() })
		return l
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	dial := func(l *Listener, port int) {
		t.Helper()
		addr := noise3Addr(t, l, 1)
		addr.Port = uint32(port)
		go func() {
			if c, err := l.Accept(ctx); err == nil {
				t.Cleanup(func() { _ = c.Close() })
			}
		}()
		c, err := newClient(t).Dial(ctx, carrier.DialRequest{Card: cardWith(t, pub), Addr: addr})
		if err != nil {
			t.Fatalf("Dial: %v", err)
		}
		t.Cleanup(func() { _ = c.Close() })
	}
	a := listen()
	p := newTap(t, a.Addr().(*net.UDPAddr))
	dial(a, p.conn.LocalAddr().(*net.UDPAddr).Port)
	_ = a.Close()
	time.Sleep(1100 * time.Millisecond) // the timestamp of an Init counts seconds

	b := listen()
	if p.replayTo(t, b.Addr().(*net.UDPAddr)) {
		t.Fatal("a restarted listener answered an Init made before it started")
	}
	dial(b, b.Addr().(*net.UDPAddr).Port)
}

// The numbers of the answers of a flow start at a random place below 2^31, so two flows that ever got the same
// keys do not walk the same nonces. A dialer that has received nothing yet reads any of them (wire.md §2.6).
func TestAnswerNumbersStartAtARandomPlace(t *testing.T) {
	mk, _ := newMaskKey(t, time.Now())
	l, err := Listen("127.0.0.1:0", ListenerConfig{Keys: []MaskKey{mk}, Profile: mustProfile(t)})
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })

	var keys packet.Keys
	seen := map[uint64]bool{}
	for i := range 8 {
		f := l.newFlow(netip.AddrPortFrom(netip.AddrFrom4([4]byte{192, 0, 2, byte(i + 1)}), 1000), keys, packet.MinInitLen, 0, time.Now())
		if f == nil {
			t.Fatal("no flow")
		}
		if f.sendN >= 1<<31 {
			t.Fatalf("first number %d", f.sendN)
		}
		seen[f.sendN] = true
	}
	if len(seen) != 8 {
		t.Fatalf("8 flows start at %d different numbers", len(seen))
	}

	dg, err := packet.SealData(keys.KR2I, keys.HPR2I, 1<<31-1, []byte("inner"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if n, _, err := packet.OpenData(keys.KR2I, keys.HPR2I, dg, new(packet.Window).Highest()); err != nil || n != 1<<31-1 {
		t.Fatalf("a first answer numbered 2^31-1 opens as %d, %v", n, err)
	}
}

// The filters of two masking keys of a node live in one store: what one has taken is still there after both were
// written and read back.
func TestFiltersOfTwoMaskKeysKeepTheirOwnRecordsInOneStore(t *testing.T) {
	kv := newMapKV()
	now := time.Now()
	pubs := [][32]byte{{1}, {2}}
	sels := [][]byte{selFor("taken with the first key"), selFor("taken with the second key")}
	var filters []*replayCache
	for i, pub := range pubs {
		filters = append(filters, acquireReplay(pub, kv, now))
		filters[i].seen(sels[i], now)
	}
	for i, pub := range pubs {
		releaseReplay(pub, filters[i], now)
	}
	for i, pub := range pubs {
		f := acquireReplay(pub, kv, now)
		if f == filters[i] {
			t.Fatal("the filter was not read back from the store")
		}
		if !f.seen(sels[i], now) {
			t.Errorf("key %d lost what it had taken", i+1)
		}
		releaseReplay(pub, f, now)
	}
}
