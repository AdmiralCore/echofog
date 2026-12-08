package node_test

import (
	"context"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/noise3"
	"github.com/echofog/echofog-core/internal/v2/chat"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/shape"
)

// Two clients without a listener talk through a relay (NETWORK-RETURN-2). One loses its network and
// gets it back; what the other wrote meanwhile waits at the sender, whose pause between attempts
// nothing at the sender ends. The one who returns has to be heard of: it calls those it was
// talking with.

type relayTrio struct {
	network *fakeNetwork // of the one that returns
	relay   *testNode
	relayAt *objects.Card
	back    *testNode // loses its network and returns
	sender  *testNode

	mu  sync.Mutex
	got map[string]time.Time
}

func (s *relayTrio) hear(in chat.Incoming) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got[in.Message.Text] = time.Now()
	return nil
}

func (s *relayTrio) waitHeard(text string, within time.Duration) (time.Time, bool) {
	for end := time.Now().Add(within); ; time.Sleep(50 * time.Millisecond) {
		s.mu.Lock()
		at, ok := s.got[text]
		s.mu.Unlock()
		if ok || time.Now().After(end) {
			return at, ok
		}
	}
}

// listenerlessClient is a client without a listener that reaches the relay over real noise3.
func listenerlessClient(t *testing.T, s *relayTrio, network *fakeNetwork) *testNode {
	t.Helper()
	var mgr *access.Manager
	n := newTestNodeFull(t, cards.Hidden, false, nil, nil,
		func(c *cards.Config) { c.Listeners = nil },
		func(c *node.Config) {
			m, err := access.New(access.Config{KV: c.Store.Store(access.Namespace), Cards: c.Cards, NoListener: true})
			if err != nil {
				t.Fatalf("access without a listener: %v", err)
			}
			mgr, c.Access, c.Chat = m, m, true
			c.ChatEvents = chat.Events{Message: s.hear}
			one := func(netip.Addr) (string, bool) { return "XX", true }
			c.Country = one
			loopback := netip.AddrFrom4([4]byte{127, 0, 0, 1})
			c.LocalInfo = carrier.LocalInfo{CountryOf: one, Addrs: []netip.Addr{loopback}}
			if network != nil {
				c.DialContext = network.dial
				c.Profile.LocalAddrs = func() []netip.Addr {
					if network.down.Load() && !network.silent.Load() {
						return nil
					}
					return []netip.Addr{loopback}
				}
			}
		})
	t.Cleanup(mgr.Close)
	n.rt.ProtectCards(func([32]byte) bool { return true }) // everybody here is a contact
	n.start(t)
	return n
}

// keep dials the relay unless the session is there, as the keeper of the desktop does.
func (s *relayTrio) keep(n *testNode, within time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	_, _, err := n.rt.Session(ctx, s.relay.id.DeviceID, node.DialOpt{Card: s.relayAt})
	return err
}

// realRelay is a relay node that listens for noise3 on this machine.
func realRelay(t *testing.T) *testNode {
	t.Helper()
	port := uint16(freeUDPPort(t))
	relay := newTestNodeFull(t, cards.Visible, false, nil, nil, func(c *cards.Config) {
		c.Flags |= objects.FlagRelay
		c.Listeners = []cards.Listener{{Suite: objects.SuiteNoise3, Host: "127.0.0.1", Port: uint32(port),
			Mask: c.Listeners[0].Mask, Shape: &pb.ShapeProfile{Id: shape.IDDefaultUDP}}}
	}, func(c *node.Config) {
		var mk noise3.MaskKey
		if err := c.Device.Masking().WithPrivate(func(k []byte) error { copy(mk.Private[:], k); return nil }); err != nil {
			t.Fatal(err)
		}
		c.ListenerSources = []node.ListenerSource{node.Noise3Listener{
			Addr: netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), port).String(), Masks: []noise3.MaskKey{mk}}}
		c.Profile.Roles = []node.Role{node.RoleRelay}
	})
	relay.start(t)
	return relay
}

// senderOpens says who opened the session of the two: the one that returns, or the other.
func newRelayTrio(t *testing.T, senderOpens bool) *relayTrio {
	t.Helper()
	s := &relayTrio{network: &fakeNetwork{}, got: map[string]time.Time{}}
	s.relay = realRelay(t)
	s.relayAt = s.relay.peerCard(t)
	s.back = listenerlessClient(t, s, s.network)
	s.sender = listenerlessClient(t, s, nil)
	for _, n := range []*testNode{s.back, s.sender} {
		if err := s.keep(n, 20*time.Second); err != nil {
			t.Fatalf("join the relay: %v", err)
		}
	}

	// they become contacts by the link of one of them, and the passes they give each other let
	// either reach the other through the relay
	owner, opener := s.sender, s.back
	if senderOpens {
		owner, opener = s.back, s.sender
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	link, _, err := owner.rt.ReachLink(ctx)
	if err != nil {
		t.Fatalf("the link: %v", err)
	}
	card, secret := openLink(t, link)
	if _, _, err := opener.rt.Session(ctx, owner.id.DeviceID, node.DialOpt{Card: card, AccessSecret: secret, Explicit: true}); err != nil {
		t.Fatalf("open the link: %v", err)
	}
	for _, pair := range [][2]*testNode{{s.back, s.sender}, {s.sender, s.back}} {
		if err := pair[0].rt.IngestPeerCard(ownCard(t, pair[1], objects.ScopePeer)); err != nil {
			t.Fatal(err)
		}
	}
	sayTo(t, opener, owner, "привет")
	if _, ok := s.waitHeard("привет", 20*time.Second); !ok {
		t.Fatal("the first message did not arrive")
	}
	sayTo(t, owner, opener, "и тебе")
	if _, ok := s.waitHeard("и тебе", 20*time.Second); !ok {
		t.Fatal("the first message back did not arrive")
	}
	// nothing waits on either side, not even a receipt: the one that returns has no reason of its own
	// to call the other
	waitFor(t, 30*time.Second, "both outboxes are empty", func() bool {
		b, a := s.back.rt.Chat().Stats(), s.sender.rt.Chat().Stats()
		return b.Outbox+b.Held == 0 && a.Outbox+a.Held == 0
	})
	return s
}

func relayReturn(t *testing.T, senderOpens, atLoss bool, outage time.Duration) {
	s := newRelayTrio(t, senderOpens)
	changed := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.back.rt.NetworkChanged(ctx, node.DialOpt{})
	}
	s.network.down.Store(true)
	if atLoss {
		changed()
	}
	sayTo(t, s.sender, s.back, "пока тебя не было")
	// the client keeps trying to reach the relay, as the keeper does
	for end := time.Now().Add(outage); time.Now().Before(end); {
		_ = s.keep(s.back, 2*time.Second)
		time.Sleep(2 * time.Second)
	}
	if _, ok := s.waitHeard("пока тебя не было", 0); ok {
		t.Fatal("a message went through while the network was down")
	}

	s.network.down.Store(false)
	back := time.Now()
	changed()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			_ = s.keep(s.back, 3*time.Second)
			select {
			case <-stop:
				return
			case <-time.After(time.Second):
			}
		}
	}()
	at, ok := s.waitHeard("пока тебя не было", 3*time.Minute)
	close(stop)
	wg.Wait()
	if !ok {
		t.Fatal("the message written during the outage did not arrive within 3 minutes of the return")
	}
	in := at.Sub(back)
	t.Logf("outage %s (the sender opened=%v, reported at the loss=%v): the message of the other side through the relay %s after the return",
		outage, senderOpens, atLoss, in.Round(100*time.Millisecond))
	if in > mailAfterReturn {
		t.Errorf("the message %s after the return, want at most %s", in.Round(100*time.Millisecond), mailAfterReturn)
	}
}

func TestNetworkReturnHearsTheOtherSideThroughARelay(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("an outage takes real time")
	}
	relayReturn(t, false, true, outageFor(t, 30*time.Second))
}

func TestNetworkReturnOfADesktopHearsTheOtherSideThroughARelay(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("an outage takes real time")
	}
	relayReturn(t, false, false, outageFor(t, 30*time.Second))
}

// The other side opened the session of the two, and the outage is too short for it to have given
// that session up.
func TestNetworkReturnAfterAShortOutageHearsTheSideThatCalled(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("an outage takes real time")
	}
	relayReturn(t, true, true, outageFor(t, 10*time.Second))
}
