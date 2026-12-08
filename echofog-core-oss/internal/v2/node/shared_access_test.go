package node_test

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/noise3"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"

	"golang.org/x/crypto/curve25519"
)

// keyedListener is the one socket of a hidden node in memory: it records the key sets it is given.
type keyedListener struct {
	*carrierQueue
	mu    sync.Mutex
	keys  []string
	until map[string]time.Time
	// reject, when set, may refuse a set before it is taken
	reject func(n int) error
	closed bool
}

func (l *keyedListener) Close() error {
	l.mu.Lock()
	l.closed = true
	l.mu.Unlock()
	return l.carrierQueue.Close()
}

func (l *keyedListener) state() (closed bool, keys int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closed, len(l.keys)
}

func (l *keyedListener) refuse(f func(int) error) {
	l.mu.Lock()
	l.reject = f
	l.mu.Unlock()
}

func (l *keyedListener) deadline(pub keys.AKey) time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.until[string(pub.Key())]
}

func (l *keyedListener) Listen(context.Context) (carrier.Listener, error) { return l, nil }

func (l *keyedListener) SetKeys(set []noise3.MaskKey) error {
	l.mu.Lock()
	reject := l.reject
	l.mu.Unlock()
	if reject != nil {
		if err := reject(len(set)); err != nil {
			return err
		}
	}
	var pubs []string
	until := map[string]time.Time{}
	for _, k := range set {
		pub, err := curve25519.X25519(k.Private[:], curve25519.Basepoint)
		if err != nil {
			return err
		}
		pubs = append(pubs, string(pub))
		until[string(pub)] = k.NotAfter
	}
	l.mu.Lock()
	l.keys, l.until = pubs, until
	l.mu.Unlock()
	return nil
}

func (l *keyedListener) installed() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.keys)
}

func (l *keyedListener) has(pub keys.AKey) bool {
	return slices.Contains(l.installed(), string(pub.Key()))
}

type shiftClock struct {
	mu    sync.Mutex
	shift time.Duration
}

func (c *shiftClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Add(c.shift)
}

func (c *shiftClock) advance(d time.Duration) {
	c.mu.Lock()
	c.shift += d
	c.mu.Unlock()
}

// newSharedAccessNode builds a hidden runtime whose one socket, at 127.0.0.1:port, answers contacts
// and invitations. A nil source binds a real noise3 listener there.
func newSharedAccessNode(t *testing.T, port int, mem *keyedListener, more ...node.ListenerSource) (*testNode, *access.Manager, *shiftClock, keys.AKey) {
	t.Helper()
	tw, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tw.Destroy)
	devices, err := tw.DeviceList(1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	mask := tw.Device.Masking().Public()
	listener := cards.Listener{Suite: objects.SuiteNoise3, Host: "127.0.0.1", Port: uint32(port), Mask: mask}
	builder, err := cards.New(cards.Config{Account: tw.Account.Public(), Device: tw.Device, HsKey: tw.Device.Handshake().Public(),
		L1Suites: []uint32{1, 2}, Role: objects.RoleUser, Listeners: []cards.Listener{listener}, Devices: devices, Visibility: cards.Hidden})
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(store.Options{Dir: t.TempDir(), Key: tw.Account.StorageKey()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	clk := &shiftClock{}
	mgr, err := access.New(access.Config{KV: st.Store(access.Namespace), Cards: builder, ContactsKey: tw.Device.Masking(),
		Listeners: []cards.Listener{listener}, SharedListener: true, Clock: clk})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	var src node.ListenerSource = mem
	if mem == nil {
		var mk noise3.MaskKey
		if err := tw.Device.Masking().WithPrivate(func(b []byte) error { copy(mk.Private[:], b); return nil }); err != nil {
			t.Fatal(err)
		}
		src = node.Noise3Listener{Addr: net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), Masks: []noise3.MaskKey{mk}}
	}
	rt, err := node.New(node.Config{Account: tw.Account, Device: tw.Device, Cards: builder, Store: st, Access: mgr,
		SharedAccessSources: append([]node.ListenerSource{src}, more...), Features: []uint32{uint32(frame.FeatureCardPush)},
		Profile: node.Profile{Platform: node.PlatformDesktop}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = rt.Stop(ctx)
	})
	n := &testNode{account: tw.Account, device: tw.Device, rt: rt, store: st, builder: builder,
		id: node.Identity{NodeID: node.NodeID(tw.Account.NodeID()), DeviceID: node.DeviceID(tw.Device.ID())}}
	n.start(t)
	return n, mgr, clk, mask
}

func contactsPublics(mgr *access.Manager) []string {
	var out []string
	for _, k := range mgr.ContactsKeys() {
		out = append(out, string(k.Public))
	}
	return out
}

// addContact makes a contact that has not got the next card yet, so a rotation keeps the old
// contacts key for the overlap.
func addContact(t *testing.T, rt *node.Runtime, mgr *access.Manager) {
	t.Helper()
	m, err := rt.MintInvitation(t.Context(), access.MintOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Redeem(t.Context(), access.RedeemRequest{PassID: m.PassID, Node: [32]byte{1}, Device: [32]byte{2}}); err != nil {
		t.Fatal(err)
	}
}

// A rotated contacts key reaches the one socket; after the overlap the old key is gone.
func TestSharedSocketFollowsTheContactsKey(t *testing.T) {
	t.Parallel()
	mem := &keyedListener{carrierQueue: newCarrierQueue()}
	server, mgr, clk, device := newSharedAccessNode(t, 4430, mem)
	ctx := t.Context()
	addContact(t, server.rt, mgr)
	minted, err := server.rt.MintInvitation(ctx, access.MintOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !mem.has(device) || !mem.has(minted.MaskKey) {
		t.Fatal("the socket lacks the contacts key or the invitation key")
	}
	rot, err := server.rt.RotateAccessKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := contactsPublics(mgr)
	if len(now) != 2 || !mem.has(keys.AKey(now[0])) || !mem.has(device) {
		t.Fatal("during the overlap the socket takes the new and the old contacts key")
	}
	if mem.has(minted.MaskKey) || len(rot.Reissued) != 1 || !mem.has(rot.Reissued[0].MaskKey) {
		t.Fatal("the rotated invitation key did not replace the old one")
	}
	// the listener itself drops the old key at its deadline, whether or not anything refreshes
	if d := mem.deadline(device); d.IsZero() || d.After(time.Now().Add(31*24*time.Hour)) {
		t.Fatalf("the old contacts key has no deadline in the listener: %v", d)
	}
	clk.advance(31 * 24 * time.Hour)
	if err := server.rt.RefreshAccess(ctx); err != nil {
		t.Fatal(err)
	}
	if mem.has(device) || !mem.has(keys.AKey(contactsPublics(mgr)[0])) {
		t.Fatal("after the overlap only the new contacts key stays")
	}
}

// Invitations never take the places of the contacts keys: the seventh shares a key.
func TestSharedSocketKeepsPlacesForTheContactsKeys(t *testing.T) {
	t.Parallel()
	mem := &keyedListener{carrierQueue: newCarrierQueue()}
	server, mgr, _, _ := newSharedAccessNode(t, 4430, mem)
	ctx := t.Context()
	addContact(t, server.rt, mgr)
	distinct := map[string]bool{}
	for i := 0; i < access.SharedInvitationKeys+1; i++ {
		m, err := server.rt.MintInvitation(ctx, access.MintOptions{})
		if err != nil {
			t.Fatal(err)
		}
		distinct[string(m.MaskKey)] = true
		if !mem.has(m.MaskKey) {
			t.Fatalf("invitation %d is not answered", i)
		}
	}
	if len(distinct) != access.SharedInvitationKeys || len(mem.installed()) != access.SharedInvitationKeys+1 {
		t.Fatalf("%d invitation keys, %d keys on the socket", len(distinct), len(mem.installed()))
	}
	// three contacts keys and six invitation keys: the current contacts key and the previous one stay
	var current string
	for range 2 {
		if _, err := server.rt.RotateAccessKeys(ctx); err != nil {
			t.Fatal(err)
		}
		next := contactsPublics(mgr)
		if current != "" && !mem.has(keys.AKey(current)) {
			t.Fatal("the previous contacts key was pushed out")
		}
		current = next[0]
		if !mem.has(keys.AKey(current)) {
			t.Fatal("the current contacts key was pushed out")
		}
	}
	if n := len(mem.installed()); n > noise3.MaxMaskKeys {
		t.Fatalf("%d keys on one socket", n)
	}
}

func loopbackPort(t *testing.T) int {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

// On a real socket: a newcomer enters by an invitation on the node's own port; without a pass, with
// a revoked or an expired invitation there is no answer.
func TestSharedSocketAdmitsByInvitationOnly(t *testing.T) {
	t.Parallel()
	server, _, clk, _ := newSharedAccessNode(t, loopbackPort(t), nil)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	mint := func() (*access.Minted, *objects.Card) {
		m, err := server.rt.MintInvitation(ctx, access.MintOptions{})
		if err != nil {
			t.Fatal(err)
		}
		c, err := objects.VerifyCard(m.Card, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return m, c
	}
	dial := func(c *objects.Card, secret []byte, wait time.Duration) (*testNode, error) {
		client := newTestNodeWith(t, cards.Visible, false, nil, nil, func(c *node.Config) {
			c.Features = []uint32{uint32(frame.FeatureCardPush)}
			lab := func(netip.Addr) (string, bool) { return "lab", true }
			c.Country, c.LocalInfo = lab, carrier.LocalInfo{CountryOf: lab, Addrs: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}
		})
		client.start(t)
		dctx, stop := context.WithTimeout(ctx, wait)
		defer stop()
		_, _, err := client.rt.Session(dctx, server.id.DeviceID, node.DialOpt{Card: c, AccessSecret: secret})
		return client, err
	}
	m, card := mint()
	if _, err := dial(card, nil, 3*time.Second); err == nil {
		t.Fatal("a hidden node answered without a pass")
	}
	client, err := dial(card, m.Secret, 20*time.Second)
	if err != nil {
		t.Fatalf("a newcomer by invitation: %v", err)
	}
	var peer *objects.Card
	waitFor(t, 10*time.Second, "peer card delivered", func() bool {
		peer = client.rt.Cards().Peer(server.id.DeviceID)
		return peer != nil
	})
	revoked, rcard := mint()
	if _, err := server.rt.RevokeAccess(ctx, revoked.PassID); err != nil {
		t.Fatal(err)
	}
	if _, err := dial(rcard, revoked.Secret, 3*time.Second); err == nil {
		t.Fatal("a revoked invitation was answered")
	}
	expired, ecard := mint()
	clk.advance(access.DefaultLinkTTL + time.Hour)
	if err := server.rt.RefreshAccess(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := dial(ecard, expired.Secret, 3*time.Second); err == nil {
		t.Fatal("an expired invitation was answered")
	}
}

// A set the socket refuses leaves it open with the contacts keys alone.
func TestSharedSocketFallsBackToTheContactsKeys(t *testing.T) {
	t.Parallel()
	mem := &keyedListener{carrierQueue: newCarrierQueue()}
	server, _, _, device := newSharedAccessNode(t, 4430, mem)
	mem.refuse(func(n int) error {
		if n > 1 {
			return errors.New("refused")
		}
		return nil
	})
	if _, err := server.rt.MintInvitation(t.Context(), access.MintOptions{}); err == nil {
		t.Fatal("the refusal is not reported")
	}
	if closed, n := mem.state(); closed || n != 1 || !mem.has(device) {
		t.Fatalf("closed %v, %d keys", closed, n)
	}
}

// A key that is gone by the time its secret is read is not a fault of the socket: it stays open,
// the update is repeated, and what still fails is installed by the next refresh.
func TestSharedSocketSurvivesAKeyRotatedUnderIt(t *testing.T) {
	t.Parallel()
	for name, times := range map[string]int{"once": 1, "every time": 1 << 20} {
		t.Run(name, func(t *testing.T) {
			mem := &keyedListener{carrierQueue: newCarrierQueue()}
			server, mgr, _, _ := newSharedAccessNode(t, 4430, mem)
			ctx := t.Context()
			left := times
			mem.refuse(func(int) error {
				if left == 0 {
					return nil
				}
				left--
				// no contacts: the rotation removes the old key at once, under the refresh
				if _, err := mgr.RotateKeys(ctx); err != nil {
					return err
				}
				return errors.New("refused")
			})
			_, _ = server.rt.MintInvitation(ctx, access.MintOptions{})
			if closed, _ := mem.state(); closed {
				t.Fatal("the only socket of the node was closed")
			}
			installed := func() bool { return mem.has(keys.AKey(contactsPublics(mgr)[0])) }
			if times == 1 {
				if !installed() {
					t.Fatal("the update was not repeated")
				}
				return
			}
			mem.refuse(nil)
			if err := server.rt.RefreshAccess(ctx); err != nil {
				t.Fatal(err)
			}
			if !installed() {
				t.Fatal("the next refresh did not install the current key")
			}
		})
	}
}

// After a refused set the socket holds the contacts keys alone, so a later update that wants the
// set installed before the refusal must install it again.
func TestSharedSocketReinstallsAfterARefusedSet(t *testing.T) {
	t.Parallel()
	mem := &keyedListener{carrierQueue: newCarrierQueue()}
	server, _, _, _ := newSharedAccessNode(t, 4430, mem)
	ctx := t.Context()
	a, err := server.rt.MintInvitation(ctx, access.MintOptions{})
	if err != nil {
		t.Fatal(err)
	}
	mem.refuse(func(n int) error {
		if n > 2 {
			return errors.New("refused")
		}
		return nil
	})
	b, err := server.rt.MintInvitation(ctx, access.MintOptions{})
	if err == nil || mem.has(a.MaskKey) {
		t.Fatalf("no fallback: %v", err)
	}
	if _, err := server.rt.RevokeAccess(ctx, b.PassID); err != nil {
		t.Fatal(err)
	}
	if !mem.has(a.MaskKey) {
		t.Fatal("the earlier invitation is not answered again")
	}
}

// A set of which one key cannot be read is repeated even though the contacts keys went in.
func TestSharedSocketRepeatsASetItCouldNotRead(t *testing.T) {
	t.Parallel()
	first := &keyedListener{carrierQueue: newCarrierQueue()}
	second := &keyedListener{carrierQueue: newCarrierQueue()}
	server, mgr, _, _ := newSharedAccessNode(t, 4430, first, second)
	ctx := t.Context()
	a, err := server.rt.MintInvitation(ctx, access.MintOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	first.refuse(func(int) (err error) {
		// between the two sockets: the second one reads a snapshot that is already stale
		once.Do(func() { _, err = mgr.Revoke(ctx, a.PassID) })
		return err
	})
	b, err := server.rt.MintInvitation(ctx, access.MintOptions{})
	if err != nil {
		t.Fatalf("the update was not repeated: %v", err)
	}
	if !second.has(b.MaskKey) || second.has(a.MaskKey) {
		t.Fatal("the second socket does not hold the current set")
	}
}

// A revoked invitation's key leaves the socket at once.
func TestSharedSocketDropsARevokedKey(t *testing.T) {
	t.Parallel()
	mem := &keyedListener{carrierQueue: newCarrierQueue()}
	server, _, _, device := newSharedAccessNode(t, 4430, mem)
	ctx := t.Context()
	m, err := server.rt.MintInvitation(ctx, access.MintOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.rt.RevokeAccess(ctx, m.PassID); err != nil {
		t.Fatal(err)
	}
	if mem.has(m.MaskKey) || !mem.has(device) {
		t.Fatalf("keys after revoke: %d", len(mem.installed()))
	}
}

// One socket, two kinds of first frame: junk datagrams before and between them neither close the
// socket nor hide it from a newcomer by invitation, nor from a contact who holds the peer card.
func TestSharedSocketSurvivesJunkFirstFrames(t *testing.T) {
	t.Parallel()
	port := loopbackPort(t)
	server, mgr, _, _ := newSharedAccessNode(t, port, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	junk := func() {
		c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		for _, n := range []int{0, 1, 31, 32, 33, 64, 200, 1200, 1400} {
			b := make([]byte, n)
			for i := range b {
				b[i] = byte(i*7 + n)
			}
			_, _ = c.Write(b)
		}
	}
	junk()
	m, err := server.rt.MintInvitation(ctx, access.MintOptions{})
	if err != nil {
		t.Fatal(err)
	}
	card, err := objects.VerifyCard(m.Card, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	client := newTestNodeWith(t, cards.Visible, false, nil, nil, func(c *node.Config) {
		c.Features = []uint32{uint32(frame.FeatureCardPush)}
		lab := func(netip.Addr) (string, bool) { return "lab", true }
		c.Country, c.LocalInfo = lab, carrier.LocalInfo{CountryOf: lab, Addrs: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}
	})
	client.start(t)
	junk()
	_, sess, err := client.rt.Session(ctx, server.id.DeviceID, node.DialOpt{Card: card, AccessSecret: m.Secret})
	if err != nil {
		t.Fatalf("a newcomer by invitation after junk: %v", err)
	}
	var peer *objects.Card
	var personal *access.Info
	waitFor(t, 10*time.Second, "peer card and personal pass", func() bool {
		peer = client.rt.Cards().Peer(server.id.DeviceID)
		list, _ := mgr.List(ctx)
		for i := range list {
			if list[i].Kind == access.Personal && list[i].State == access.Active {
				personal = &list[i]
			}
		}
		return peer != nil && personal != nil
	})
	// a live session would be reused: end it, so the next dial is a fresh first frame
	end, _ := client.rt.SessionEnd(server.id.DeviceID)
	_ = sess.Close()
	if end != nil {
		select {
		case <-end:
		case <-time.After(10 * time.Second):
			t.Fatal("the first session did not end")
		}
	}
	junk()
	// the same node again, now as a contact: the contacts key of the peer card, no invitation secret
	if _, _, err := client.rt.Session(ctx, server.id.DeviceID, node.DialOpt{Card: peer, AccessSecret: personal.Secret}); err != nil {
		t.Fatalf("a contact on the same socket after junk: %v", err)
	}
}
