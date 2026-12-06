package node_test

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/noise3"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/service"
	"github.com/echofog/echofog-core/internal/v2/shape"
)

// The network of a client goes away and comes back (NETWORK-RETURN-1). The carriers are the real
// noise3 ones over loopback, so the handshakes, their timeouts, the pauses of the carrier pairs and
// the timers of the session are the ones of the product; only the network under the client is the
// test's.

const (
	// sessionAfterReturn and mailAfterReturn are how long the client may take, from the moment the
	// platform says the network is back, to have a session again and to have delivered what waited.
	sessionAfterReturn = 10 * time.Second
	mailAfterReturn    = 15 * time.Second
)

// fakeNetwork is the network of one node. While it is down no socket can be opened, nothing can be
// sent, and what arrives is lost.
type fakeNetwork struct {
	down atomic.Bool
	// silent makes the outage a black hole: sockets open and writes succeed, nothing gets through
	// (a router without an uplink). Otherwise both fail at once (the device has no network).
	silent atomic.Bool
}

var errNoNetwork = &net.OpError{Op: "write", Net: "udp", Err: syscall.ENETUNREACH}

func (n *fakeNetwork) dial(ctx context.Context, network, address string) (net.Conn, error) {
	if n.down.Load() && !n.silent.Load() {
		return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ENETUNREACH}
	}
	var d net.Dialer
	c, err := d.DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}
	return &fakeConn{Conn: c, n: n}, nil
}

type fakeConn struct {
	net.Conn
	n *fakeNetwork
}

func (c *fakeConn) Write(b []byte) (int, error) {
	if c.n.down.Load() {
		if c.n.silent.Load() {
			return len(b), nil
		}
		return 0, errNoNetwork
	}
	return c.Conn.Write(b)
}

func (c *fakeConn) Read(b []byte) (int, error) {
	for {
		k, err := c.Conn.Read(b)
		if err != nil || !c.n.down.Load() {
			return k, err
		}
	}
}

// inOneCountry puts the node and whoever it dials on the loopback in one country: noise3 goes
// directly only inside one (wire.md section 1).
func inOneCountry(c *node.Config) {
	one := func(netip.Addr) (string, bool) { return "XX", true }
	c.Country = one
	c.LocalInfo = carrier.LocalInfo{CountryOf: one, Addrs: []netip.Addr{netip.AddrFrom4([4]byte{127, 0, 0, 1})}}
}

// returnPair is a node with a real noise3 listener and a client without one, both with chat.
type returnPair struct {
	network *fakeNetwork
	a, b    *testNode
	card    *objects.Card

	mu  sync.Mutex
	got map[string]time.Time
	n   map[string]int // how many times each text came
}

func newReturnPair(t *testing.T) *returnPair {
	t.Helper()
	p := &returnPair{network: &fakeNetwork{}, got: map[string]time.Time{}, n: map[string]int{}}
	port := uint16(freeUDPPort(t))
	p.b = newTestNodeFull(t, cards.Visible, false, nil, nil, func(c *cards.Config) {
		c.Listeners = []cards.Listener{{Suite: objects.SuiteNoise3, Host: "127.0.0.1", Port: uint32(port),
			Mask: c.Listeners[0].Mask, Shape: &pb.ShapeProfile{Id: shape.IDDefaultUDP}}}
	}, func(c *node.Config) {
		var mk noise3.MaskKey
		if err := c.Device.Masking().WithPrivate(func(k []byte) error { copy(mk.Private[:], k); return nil }); err != nil {
			t.Fatal(err)
		}
		c.ListenerSources = []node.ListenerSource{node.Noise3Listener{
			Addr: netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), port).String(), Masks: []noise3.MaskKey{mk}}}
		c.Chat = true
		c.ChatEvents = chat.Events{Message: p.hear}
	})
	p.a = newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) {
		c.Chat = true
		c.ChatEvents = chat.Events{Message: p.hear}
		c.DialContext = p.network.dial
		// like the callback of a phone: no address while the device has no network
		c.Profile.LocalAddrs = func() []netip.Addr {
			if p.network.down.Load() && !p.network.silent.Load() {
				return nil
			}
			return []netip.Addr{netip.AddrFrom4([4]byte{127, 0, 0, 1})}
		}
		inOneCountry(c)
	})
	p.b.start(t)
	p.a.start(t)
	p.card = p.b.peerCard(t)
	return p
}

func (p *returnPair) hear(in chat.Incoming) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.got[in.Message.Text] = time.Now()
	p.n[in.Message.Text]++
	return nil
}

// session dials the node unless a session that carries a stream is there, as the keeper of the
// desktop and whoever has something to send do.
func (p *returnPair) session(within time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	_, st, err := p.a.rt.Open(ctx, p.b.id.DeviceID, service.Chat, node.DialOpt{Card: p.card})
	if err != nil {
		return err
	}
	// a stream that opens on a dead session proves nothing: ask the node something over it
	_ = st.Close()
	_, _, err = p.a.rt.Session(ctx, p.b.id.DeviceID, node.DialOpt{Card: p.card})
	return err
}

func (p *returnPair) say(t *testing.T, text string) { t.Helper(); sayTo(t, p.a, p.b, text) }

func sayTo(t *testing.T, from, to *testNode, text string) {
	t.Helper()
	if _, err := from.rt.Chat().Send(context.Background(), [32]byte(to.id.NodeID),
		&chatpb.PersonalMessageProto{Text: text, Timestamp: time.Now().Unix()}); err != nil {
		t.Fatalf("Send: %v", err)
	}
}

func (p *returnPair) heard(text string) (time.Time, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	at, ok := p.got[text]
	return at, ok
}

func (p *returnPair) waitHeard(t *testing.T, text string, within time.Duration) (time.Time, bool) {
	t.Helper()
	for end := time.Now().Add(within); ; time.Sleep(50 * time.Millisecond) {
		if at, ok := p.heard(text); ok {
			return at, true
		}
		if time.Now().After(end) {
			return time.Time{}, false
		}
	}
}

// liveSessions are the sessions of the client with a path.
func (p *returnPair) liveSessions() (ids [][16]byte) {
	for _, est := range node.TableSessions(p.a.rt) {
		select {
		case <-est.Session.Done():
			continue
		default:
		}
		if _, _, ok := est.Paths(); ok && !est.Session.GoingAway() {
			ids = append(ids, est.SID)
		}
	}
	return ids
}

// networkReturn runs one outage and measures the way back. atLoss says the platform also reports
// the moment the network goes away (Android does); the keeper of the desktop reports the return.
func networkReturn(t *testing.T, silent, atLoss bool, outage time.Duration) {
	p := newReturnPair(t)
	if err := p.session(20 * time.Second); err != nil {
		t.Fatalf("the first session: %v", err)
	}
	if err := p.a.rt.IngestPeerCard(ownCard(t, p.b, objects.ScopePeer)); err != nil {
		t.Fatal(err)
	}
	if err := p.b.rt.IngestPeerCard(ownCard(t, p.a, objects.ScopePeer)); err != nil {
		t.Fatal(err)
	}
	p.say(t, "до обрыва")
	if _, ok := p.waitHeard(t, "до обрыва", 20*time.Second); !ok {
		t.Fatal("the message before the outage did not arrive")
	}
	before := p.liveSessions()

	// the network goes away; the platform says so
	p.network.silent.Store(silent)
	p.network.down.Store(true)
	changed := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = p.a.rt.NetworkChanged(ctx, node.DialOpt{})
	}
	if atLoss {
		changed()
	}
	p.say(t, "во время обрыва")
	sayTo(t, p.b, p.a, "к вернувшемуся")
	// during the outage the client keeps trying, as the keeper does
	for end := time.Now().Add(outage); time.Now().Before(end); {
		_ = p.session(2 * time.Second)
		time.Sleep(2 * time.Second)
	}
	if _, ok := p.heard("во время обрыва"); ok {
		t.Fatal("a message went through while the network was down")
	}

	p.network.down.Store(false)
	back := time.Now()
	changed()
	var sessionIn time.Duration
	var last error
	for sessionIn == 0 && time.Since(back) < 4*time.Minute {
		if last = p.session(3 * time.Second); last == nil {
			// a session that was there before counts only if it still carries: the mail tells
			now := p.liveSessions()
			if len(now) > 0 && (!slices.Equal(now, before) || p.carries(t)) {
				sessionIn = time.Since(back)
				break
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	if sessionIn == 0 {
		t.Fatalf("no session within 4 minutes of the return: %v", last)
	}
	at, ok := p.waitHeard(t, "во время обрыва", 4*time.Minute)
	if !ok {
		t.Fatal("the message of the outage did not arrive within 4 minutes of the return")
	}
	mailIn := at.Sub(back)
	toA, ok := p.waitHeard(t, "к вернувшемуся", 4*time.Minute)
	if !ok {
		t.Fatal("the message to the client did not arrive within 4 minutes of the return")
	}
	inIn := toA.Sub(back)
	t.Logf("outage %s (silent=%v, reported at the loss=%v): a session %s after the return, what the client wrote %s, what was written to it %s",
		outage, silent, atLoss, sessionIn.Round(100*time.Millisecond), mailIn.Round(100*time.Millisecond), inIn.Round(100*time.Millisecond))
	if sessionIn > sessionAfterReturn {
		t.Errorf("a session %s after the return, want at most %s", sessionIn.Round(100*time.Millisecond), sessionAfterReturn)
	}
	if mailIn > mailAfterReturn || inIn > mailAfterReturn {
		t.Errorf("the messages %s and %s after the return, want at most %s", mailIn.Round(100*time.Millisecond),
			inIn.Round(100*time.Millisecond), mailAfterReturn)
	}
}

// carries says whether the session carries something now: a probe message arrives soon.
func (p *returnPair) carries(t *testing.T) bool {
	t.Helper()
	text := "проба " + time.Now().Format(time.RFC3339Nano)
	p.say(t, text)
	_, ok := p.waitHeard(t, text, 3*time.Second)
	return ok
}

// outageFor is the length of the outage: NETWORK_OUTAGE overrides it for measurements.
func outageFor(t *testing.T, def time.Duration) time.Duration {
	t.Helper()
	s := os.Getenv("NETWORK_OUTAGE")
	if s == "" {
		return def
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		t.Fatal(errors.New("NETWORK_OUTAGE is not a positive duration"))
	}
	return d
}

func TestNetworkReturnsAfterTheDeviceHadNone(t *testing.T) {
	if testing.Short() {
		t.Skip("an outage takes real time")
	}
	networkReturn(t, false, true, outageFor(t, 30*time.Second))
}

// A phone reports the loss and, a few seconds later, the return. The loss lifts nothing, so it does
// not stand in the way of the return.
func TestNetworkReturnsSoonAfterAShortOutage(t *testing.T) {
	if testing.Short() {
		t.Skip("an outage takes real time")
	}
	networkReturn(t, false, true, outageFor(t, 10*time.Second))
}

func TestNetworkReturnsToADesktopThatHadNone(t *testing.T) {
	if testing.Short() {
		t.Skip("an outage takes real time")
	}
	networkReturn(t, false, false, outageFor(t, 30*time.Second))
}

func TestNetworkReturnsAfterABlackHole(t *testing.T) {
	if testing.Short() {
		t.Skip("an outage takes real time")
	}
	networkReturn(t, true, true, outageFor(t, 30*time.Second))
}

// A session that lost every path is not what the node is connected by. After the platform said the
// network changed, none is left: whoever counts the live ones (the keeper) dials again at once, not
// when the grace of the session is over.
func TestNetworkChangeLeavesNoSessionWithoutAPath(t *testing.T) {
	p := newReturnPair(t)
	if err := p.session(20 * time.Second); err != nil {
		t.Fatalf("the first session: %v", err)
	}
	p.network.down.Store(true)
	for end := time.Now().Add(20 * time.Second); len(p.liveSessions()) > 0; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the session kept its path without a network")
		}
		_ = p.session(time.Second) // something to send: the write finds the network gone
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = p.a.rt.NetworkChanged(ctx, node.DialOpt{})
	for end := time.Now().Add(2 * time.Second); p.a.rt.LiveCount() > 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d session(s) without a path count as live after the change", p.a.rt.LiveCount())
		}
	}
}

// A dial that went out before the change and fails after it says nothing about the new network: it
// leaves no pause on the pair.
func TestNetworkChangeIsNotUndoneByADialItOvertook(t *testing.T) {
	if testing.Short() {
		t.Skip("a handshake timeout takes real time")
	}
	p := newReturnPair(t)
	p.network.silent.Store(true)
	p.network.down.Store(true)
	old := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_, _, err := p.a.rt.Session(ctx, p.b.id.DeviceID, node.DialOpt{Card: p.card})
		old <- err
	}()
	time.Sleep(time.Second) // the dial is out
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = p.a.rt.NetworkChanged(ctx, node.DialOpt{})
	select {
	case err := <-old:
		if err == nil {
			t.Fatal("a dial into a black hole succeeded")
		}
	case <-time.After(50 * time.Second):
		t.Fatal("the dial into a black hole did not give up")
	}
	p.network.down.Store(false)
	if err := p.session(8 * time.Second); err != nil {
		t.Fatalf("the dial after the one the change overtook: %v", err)
	}
}

// The loop that fetches from the mailbox doubles its pause with every round that fails, up to
// minutes. The return of the network ends that pause as well: what waits on the relay is not left
// there until the pause runs out.
func TestNetworkChangeWakesTheMailboxFetch(t *testing.T) {
	if testing.Short() {
		t.Skip("the pause of the fetch loop takes real time to grow")
	}
	w := newMailboxWorld(t)
	var down atomic.Bool
	down.Store(true)
	rcpt := newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) {
		c.Chat = true
		c.MailboxRelays = func() [][32]byte { return [][32]byte{[32]byte(w.m.id.DeviceID)} }
		c.ChatContacts = func() [][32]byte { return nil }
		c.MailboxWait = time.Second
	})
	rcpt.start(t)
	dial := w.dialOpts(t)
	node.SetMailboxClientOpts(rcpt.rt, func(device [32]byte) node.DialOpt {
		if down.Load() {
			return node.DialOpt{} // no way to the relay
		}
		return dial(device)
	})
	// rounds fail at about 0, 2, 6 and 14 s: the next one is due at about 30 s
	time.Sleep(16 * time.Second)
	if q := node.MailboxQueues(rcpt.rt); len(q) != 0 {
		t.Fatalf("a queue appeared without a way to the relay: %v", q)
	}
	down.Store(false)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = rcpt.rt.NetworkChanged(ctx, node.DialOpt{})
	for end := time.Now().Add(6 * time.Second); len(node.MailboxQueues(rcpt.rt)) == 0; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the fetch loop did not come back to the relay within 6 s of the change")
		}
	}
}
