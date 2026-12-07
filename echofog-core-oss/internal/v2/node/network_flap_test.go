package node_test

import (
	"context"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier/noise3"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/shape"
)

// noise3Server is a node with a real noise3 listener on a port of its own on the loopback. The pair
// of the carrier policy is the address without the port: two of them are one pair.
func noise3Server(t *testing.T) *testNode {
	t.Helper()
	port := uint16(freeUDPPort(t))
	n := newTestNodeFull(t, cards.Visible, false, nil, nil, func(c *cards.Config) {
		c.Listeners = []cards.Listener{{Suite: objects.SuiteNoise3, Host: "127.0.0.1", Port: uint32(port),
			Mask: c.Listeners[0].Mask, Shape: &pb.ShapeProfile{Id: shape.IDDefaultUDP}}}
	}, func(c *node.Config) {
		var mk noise3.MaskKey
		if err := c.Device.Masking().WithPrivate(func(k []byte) error { copy(mk.Private[:], k); return nil }); err != nil {
			t.Fatal(err)
		}
		c.ListenerSources = []node.ListenerSource{node.Noise3Listener{
			Addr: netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), port).String(), Masks: []noise3.MaskKey{mk}}}
	})
	n.start(t)
	return n
}

// countingNetwork is a black hole that notes when a socket was opened: one for every handshake.
type countingNetwork struct {
	fakeNetwork
	mu     sync.Mutex
	opened []time.Time
}

func (n *countingNetwork) dial(ctx context.Context, network, address string) (net.Conn, error) {
	n.mu.Lock()
	n.opened = append(n.opened, time.Now())
	n.mu.Unlock()
	return n.fakeNetwork.dial(ctx, network, address)
}

// Two peers behind one address are dialed at once while the platform reports a change of the
// network every second (acceptance of NETWORK-RETURN-1, B1).
func TestNetworkFlappingCostsAPairOfTwoPeersFewHandshakes(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("a minute of a flapping network takes a minute")
	}
	hole := &countingNetwork{}
	hole.silent.Store(true)
	hole.down.Store(true)
	servers := []*testNode{noise3Server(t), noise3Server(t)}
	a := newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) {
		inOneCountry(c)
		c.DialContext = hole.dial
	})
	a.start(t)
	cardsOf := []*objects.Card{servers[0].peerCard(t), servers[1].peerCard(t)}

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
	}()
	changed := func() {
		c, done := context.WithTimeout(ctx, 5*time.Second)
		defer done()
		_ = a.rt.NetworkChanged(c, node.DialOpt{})
	}
	changed() // the flapping begins before anybody dials
	start := time.Now()
	for i, srv := range servers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				c, done := context.WithTimeout(ctx, 20*time.Second)
				_, _, _ = a.rt.Session(c, srv.id.DeviceID, node.DialOpt{Card: cardsOf[i]})
				done()
				select {
				case <-ctx.Done():
				case <-time.After(200 * time.Millisecond):
				}
			}
		}()
	}
	for time.Since(start) < 59*time.Second {
		time.Sleep(time.Second)
		changed()
	}
	hole.mu.Lock()
	var at []time.Duration
	for _, o := range hole.opened {
		at = append(at, o.Sub(start).Round(100*time.Millisecond))
	}
	hole.mu.Unlock()
	t.Logf("handshakes of the pair in a minute of one change a second, at %v", at)
	if len(at) < 2 || len(at) > 3 {
		t.Fatalf("%d handshakes on the pair in the first minute, want 2 or 3", len(at))
	}
}

// A dial the network changed under spends nothing of the share of its dial run: the network that is
// there now gets the whole of it.
func TestNetworkChangeLeavesTheDialRunItsShare(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("two handshake timeouts take real time")
	}
	p := newReturnPair(t)
	p.network.silent.Store(true)
	p.network.down.Store(true)
	run, end := p.a.rt.BeginDialRun(context.Background())
	defer end()
	dial := func() <-chan error {
		out := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(run, 40*time.Second)
			defer cancel()
			_, _, err := p.a.rt.Session(ctx, p.b.id.DeviceID, node.DialOpt{Card: p.card})
			out <- err
		}()
		return out
	}
	first := dial()
	time.Sleep(time.Second) // the dial is out
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = p.a.rt.NetworkChanged(ctx, node.DialOpt{})
	if err := <-first; err == nil {
		t.Fatal("a dial into a black hole succeeded")
	}
	if err := <-dial(); err == nil { // this one fails on the network that is there
		t.Fatal("a dial into a black hole succeeded")
	}
	p.network.down.Store(false)
	if err := <-dial(); err != nil {
		t.Fatalf("the third dial of the run: %v", err)
	}
}
