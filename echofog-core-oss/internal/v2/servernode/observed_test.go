package servernode_test

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/servernode"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// A real server knows the address of whoever it accepted a session from.
func TestServerKnowsTheAddressOfACaller(t *testing.T) {
	dir, _ := profile(t, false)
	srv, _ := startServer(t, dir)
	raw, err := srv.PeerCard(context.Background())
	if err != nil {
		t.Fatalf("PeerCard: %v", err)
	}
	card, err := objects.VerifyCard(raw, time.Now())
	if err != nil {
		t.Fatalf("VerifyCard: %v", err)
	}
	client := newClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, _, err := client.Session(ctx, node.DeviceID(card.DeviceID), node.DialOpt{Card: card}); err != nil {
		t.Fatalf("client Session: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		ss := servernode.Runtime(srv).Status().Sessions
		if len(ss) > 0 {
			if a := ss[0].Remote.Addr(); !a.IsValid() || !a.Unmap().IsLoopback() {
				t.Fatalf("the server sees the caller at %v, want its loopback address", ss[0].Remote)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the server has no session")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// placed is a memory carrier with a network identity.
type placed struct {
	mux.Carrier
	local, remote netip.AddrPort
}

func (c placed) LocalAddr() net.Addr  { return net.UDPAddrFromAddrPort(c.local) }
func (c placed) RemoteAddr() net.Addr { return net.UDPAddrFromAddrPort(c.remote) }

type queue struct {
	ch   chan mux.Carrier
	done chan struct{}
	once sync.Once
}

func (q *queue) Listen(context.Context) (carrier.Listener, error) { return q, nil }
func (q *queue) Addr() net.Addr                                   { return nil }
func (q *queue) Close() error                                     { q.once.Do(func() { close(q.done) }); return nil }
func (q *queue) Accept(ctx context.Context) (mux.Carrier, error) {
	select {
	case c := <-q.ch:
		return c, nil
	case <-q.done:
		return nil, errors.New("queue closed")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// bareNode is a started runtime; with a host it is visible and listens on q.
func bareNode(t *testing.T, host string, q *queue, mutate func(*node.Config)) (*node.Runtime, *cards.CardBuilder) {
	t.Helper()
	tw, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	devices, err := tw.DeviceList(1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	cc := cards.Config{Account: tw.Account.Public(), Device: tw.Device, HsKey: tw.Device.Handshake().Public(),
		Role: objects.RoleUser, Devices: devices, Visibility: cards.Hidden}
	ncfg := node.Config{Account: tw.Account, Device: tw.Device,
		Profile: node.Profile{Platform: node.PlatformDesktop}, Features: node.AppFeatures()}
	if host != "" {
		cc.Visibility = cards.Visible
		cc.Listeners = []cards.Listener{{Suite: objects.SuiteNoise3, Host: host, Port: 443, Mask: tw.Device.Masking().Public()}}
		ncfg.ListenerSources = []node.ListenerSource{servernode.Counted(q)}
	}
	builder, err := cards.New(cc)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(store.Options{Dir: t.TempDir(), Key: tw.Account.StorageKey()})
	if err != nil {
		t.Fatal(err)
	}
	ncfg.Cards, ncfg.Store = builder, st
	if mutate != nil {
		mutate(&ncfg)
	}
	rt, err := node.New(ncfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = rt.Stop(c)
		_ = st.Close()
		tw.Destroy()
	})
	return rt, builder
}

// Two anchors in different networks, each behind the counting of a server, name the client its public
// address, and the client finds its country by it with nothing set by hand.
func TestTwoServerAnchorsConfirmTheCountryOfAClient(t *testing.T) {
	seen := netip.MustParseAddrPort("8.8.8.8:4000")
	client, _ := bareNode(t, "", nil, func(c *node.Config) {
		c.Country = func(ip netip.Addr) (string, bool) { return "UA", ip == seen.Addr() }
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, host := range []string{"5.6.1.1", "9.10.1.1"} {
		q := &queue{ch: make(chan mux.Carrier, 1), done: make(chan struct{})}
		anchor, builder := bareNode(t, host, q, nil)
		ic, err := builder.Current(ctx, objects.ScopePeer)
		if err != nil {
			t.Fatal(err)
		}
		card, err := objects.VerifyCard(ic.Envelope, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		at := netip.AddrPortFrom(netip.MustParseAddr(host), 443)
		pair := memcarrier.NewQUIC()
		q.ch <- placed{Carrier: pair.Server, local: at, remote: seen}
		if _, _, err := client.Session(ctx, node.DeviceID(anchor.Status().Device), node.DialOpt{Card: card, Explicit: true,
			Carrier: placed{Carrier: pair.Client, local: netip.MustParseAddrPort("192.168.1.2:5000"), remote: at}}); err != nil {
			t.Fatalf("dial the anchor at %s: %v", host, err)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if cc, src := client.OwnCountry(); cc == "UA" && src == node.CountryAuto {
			return
		}
		if time.Now().After(deadline) {
			cc, src := client.OwnCountry()
			ip, ok := client.PublicAddr()
			t.Fatalf("country %q (%v), public address %v %v; want UA found by itself", cc, src, ip, ok)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
