package node

import (
	"bytes"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/clock"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/punch"
	"github.com/echofog/echofog-core/internal/v2/secret"
	"github.com/echofog/echofog-core/internal/v2/session"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// reachTestRuntime is a runtime with only what the grant rules need.
func reachTestRuntime(t *testing.T) *Runtime {
	t.Helper()
	acc, err := identity.FromMnemonic("abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about", "")
	if err != nil {
		t.Fatal(err)
	}
	dev, err := identity.NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	key := secret.New(bytes.Repeat([]byte{5}, 32))
	st, err := store.Open(store.Options{Dir: t.TempDir(), Key: key})
	if err != nil {
		t.Fatal(err)
	}
	clk, err := clock.New(clock.Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = st.Close()
		acc.Destroy()
		dev.Destroy()
		key.Destroy()
	})
	r := &Runtime{cfg: Config{Account: acc, Device: dev, Store: st}, clock: clk, admitted: map[*session.Established]admission{}}
	if err := r.openReachStore(); err != nil {
		t.Fatal(err)
	}
	return r
}

// dialedWithPass is a session this node opened with a pass to the device.
func dialedWithPass(r *Runtime, device byte) *session.Established {
	return &session.Established{Session: &mux.Session{}, Role: session.RoleInitiator,
		Peer:  &handshake.CardInfo{DeviceID: [32]byte{device}, NodeID: [32]byte{device, 1}},
		Local: session.LocalIdentity{Device: r.cfg.Device, AccessSecret: bytes.Repeat([]byte{9}, 16)}}
}

func grantFrame(secretByte byte, notAfter time.Time) frame.Frame {
	g := frame.PassGrant{Secret: bytes.Repeat([]byte{secretByte}, 16), NotAfter: uint64(notAfter.Unix())}
	return frame.Frame{Type: frame.TypePassGrant, Flags: frame.FlagIgnorable, Payload: g.Append(nil)}
}

func TestReachGrantIsTakenOnlyOnAPassSession(t *testing.T) {
	t.Parallel()
	r := reachTestRuntime(t)
	soon := time.Now().Add(24 * time.Hour)

	for name, make := range map[string]func(*session.Established){
		"no pass":                     func(e *session.Established) { e.Local.AccessSecret = nil },
		"a throwaway identity":        func(e *session.Established) { e.Local.Throwaway = true },
		"an identity of another kind": func(e *session.Established) { e.Local.Device = nil },
		"answered, but no pass booked": func(e *session.Established) {
			e.Role, e.Access = session.RoleResponder, &handshake.AccessInfo{}
		},
	} {
		est := dialedWithPass(r, 1)
		make(est)
		r.acceptGrant(est, grantFrame(1, soon))
		if r.reachSecret([32]byte{1}) != nil {
			t.Fatalf("a grant was taken on %s", name)
		}
	}

	est := dialedWithPass(r, 2)
	r.acceptGrant(est, grantFrame(2, soon))
	if !bytes.Equal(r.reachSecret([32]byte{2}), bytes.Repeat([]byte{2}, 16)) {
		t.Fatal("the grant of a pass session is not kept under the device of the session")
	}
	// one grant per session per minute
	r.acceptGrant(est, grantFrame(3, soon))
	if !bytes.Equal(r.reachSecret([32]byte{2}), bytes.Repeat([]byte{2}, 16)) {
		t.Fatal("a second grant within a minute replaced the first")
	}
}

func TestReachGrantTerm(t *testing.T) {
	t.Parallel()
	r := reachTestRuntime(t)
	for name, at := range map[string]time.Time{
		"past":            time.Now().Add(-time.Minute),
		"over a year off": time.Now().Add(access.MaxPersonalTTL + time.Hour),
	} {
		r.acceptGrant(dialedWithPass(r, 4), grantFrame(4, at))
		if r.reachSecret([32]byte{4}) != nil {
			t.Fatalf("a grant with a term in the %s was taken", name)
		}
	}
	r.acceptGrant(dialedWithPass(r, 5), frame.Frame{Type: frame.TypePassGrant, Payload: []byte{1, 2, 3}})
	if r.reachSecret([32]byte{5}) != nil {
		t.Fatal("a damaged grant was taken")
	}
}

func TestReachStoreForgetsAnAccount(t *testing.T) {
	t.Parallel()
	r := reachTestRuntime(t)
	soon := time.Now().Add(time.Hour)
	r.acceptGrant(dialedWithPass(r, 6), grantFrame(6, soon))
	r.acceptGrant(dialedWithPass(r, 7), grantFrame(7, soon))
	if err := r.reach.store.forgetNode([32]byte{6, 1}); err != nil {
		t.Fatal(err)
	}
	if r.reachSecret([32]byte{6}) != nil || r.reachSecret([32]byte{7}) == nil {
		t.Fatal("forgetting an account drops its devices and nothing else")
	}
}

// reachOnly gives the runtime an access manager of a node without a listener.
func reachOnly(t *testing.T, r *Runtime, barred map[[32]byte]bool) {
	t.Helper()
	m, err := access.New(access.Config{KV: r.cfg.Store.Store(access.Namespace), Cards: noCards{}, NoListener: true,
		Barred: func(n [32]byte) bool { return barred[n] }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	r.accessMgr = m
}

// noCards is a card issuer these tests never ask.
type noCards struct{ access.CardIssuer }

// A grant of a blocked account is not kept, whatever session it comes on (review H1).
func TestReachGrantOfABarredAccountIsIgnored(t *testing.T) {
	t.Parallel()
	r := reachTestRuntime(t)
	barred := map[[32]byte]bool{{8, 1}: true}
	reachOnly(t, r, barred)
	r.acceptGrant(dialedWithPass(r, 8), grantFrame(8, time.Now().Add(time.Hour)))
	if r.reachSecret([32]byte{8}) != nil {
		t.Fatal("a blocked account planted its pass again")
	}
}

// A node without a listener asks for the address exchange only towards a contact the user keeps:
// not towards a redeemer it answers (review M2).
func TestReachNoAddressExchangeWithAStranger(t *testing.T) {
	t.Parallel()
	r := reachTestRuntime(t)
	peerCard := &objects.Card{Scope: objects.ScopePeer, NodeID: [32]byte{3}}
	secretOfPeer := bytes.Repeat([]byte{1}, 16)
	if !r.mayAskAddress(peerCard, secretOfPeer, false) {
		t.Fatal("a node with a listener asks as before")
	}
	reachOnly(t, r, nil)
	if r.mayAskAddress(peerCard, secretOfPeer, false) {
		t.Fatal("asked for the address of a stranger, giving it ours")
	}
	keeps := func(n [32]byte) bool { return n == [32]byte{3} }
	r.protectFn.Store(&keeps)
	if !r.mayAskAddress(peerCard, secretOfPeer, false) {
		t.Fatal("an accepted contact")
	}
	invite := &objects.Card{Scope: objects.ScopeInvite, NodeID: [32]byte{3}}
	if r.mayAskAddress(invite, secretOfPeer, true) {
		t.Fatal("asked while dialing with a link")
	}
	// the card of the link stays in the book: a dial by the pass the contact gave is none by the link
	if !r.mayAskAddress(invite, secretOfPeer, false) {
		t.Fatal("not asked of a contact dialed by its pass, with the card of its link")
	}
	if r.mayAskAddress(&objects.Card{Scope: objects.ScopeInvite, NodeID: [32]byte{4}}, secretOfPeer, false) {
		t.Fatal("asked with the card of a link of somebody who is no contact")
	}
}

type fixedWays struct{ secret []byte }

func (fixedWays) Member(string, [32]byte) bool  { return true }
func (w fixedWays) Way([32]byte) ([]byte, bool) { return w.secret, w.secret != nil }

// A pass the device gave this node alone wins over the way a space tells; that wins over the secret
// of a link, which may be spent or revoked (review F7).
func TestReachWayOfADevice(t *testing.T) {
	t.Parallel()
	r := reachTestRuntime(t)
	device := [32]byte{4}
	if err := r.reach.store.put(reachEntry{secret: bytes.Repeat([]byte{1}, 16), notAfter: time.Now().Add(time.Hour),
		node: [32]byte{4, 1}, device: device, shared: true}); err != nil {
		t.Fatal(err)
	}
	if s, space, shared := r.dialSecret(device); s == nil || s[0] != 1 || space || !shared {
		t.Fatalf("a link's secret alone: %v %v %v", s, space, shared)
	}
	ways := SpaceWays(fixedWays{bytes.Repeat([]byte{2}, 16)})
	r.spaces.Store(&ways)
	if s, space, shared := r.dialSecret(device); s == nil || s[0] != 2 || !space || shared {
		t.Fatalf("a space's way beside a link's secret: %v %v %v", s, space, shared)
	}
	if err := r.reach.store.put(reachEntry{secret: bytes.Repeat([]byte{3}, 16), notAfter: time.Now().Add(time.Hour),
		node: [32]byte{4, 1}, device: device}); err != nil {
		t.Fatal(err)
	}
	if s, space, shared := r.dialSecret(device); s == nil || s[0] != 3 || space || shared {
		t.Fatalf("a pass of its own: %v %v %v", s, space, shared)
	}
}

// INCOMING is answered only for a rendezvous ID of a pass that is active now.
func TestReachIncomingTarget(t *testing.T) {
	t.Parallel()
	s := bytes.Repeat([]byte{8}, 16)
	noon := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	night := time.Date(2026, 12, 1, 1, 59, 0, 0, time.UTC)
	active := []access.Info{{Kind: access.Personal, State: access.Active, Secret: s}}
	id := func(at time.Time, delta int) []byte {
		v := punch.RendezvousID(s, punch.Day(at)+uint32(delta))
		return v[:]
	}
	for _, c := range []struct {
		name   string
		passes []access.Info
		target []byte
		now    time.Time
		want   bool
	}{
		{"today", active, id(noon, 0), noon, true},
		{"tomorrow", active, id(noon, 1), noon, true},
		{"yesterday after two", active, id(noon, -1), noon, false},
		{"yesterday in the first two hours", active, id(night, -1), night, true},
		{"the day after tomorrow", active, id(noon, 2), noon, false},
		{"a node ID", active, bytes.Repeat([]byte{1}, 32), noon, false},
		{"a short target", active, id(noon, 0)[:31], noon, false},
		{"a revoked pass", []access.Info{{State: access.Revoked, Secret: s}}, id(noon, 0), noon, false},
		{"an expired pass", []access.Info{{State: access.Expired, Secret: s}}, id(noon, 0), noon, false},
		{"no pass", nil, id(noon, 0), noon, false},
	} {
		if _, ok := ownRendezvous(c.passes, c.target, c.now); ok != c.want {
			t.Errorf("%s: answered %v", c.name, ok)
		}
	}
}

func TestReachCircuitLimitsPerID(t *testing.T) {
	t.Parallel()
	c := newRelayClient(nil)
	id := [32]byte{1}
	_, first, _ := c.takeCircuit(id, nil, nil)
	if ok, _, _ := c.takeCircuit(id, nil, nil); !ok {
		t.Fatal("the second handshake on an ID")
	}
	if ok, _, _ := c.takeCircuit(id, nil, nil); ok {
		t.Fatal("a third handshake on one ID at once")
	}
	first()
	if ok, _, _ := c.takeCircuit(id, nil, nil); !ok {
		t.Fatal("a finished handshake frees the place")
	}
}

// open takes a circuit of an invitation and ends its handshake at once.
func openCircuit(c *relayClient, rid byte, pass access.PassID, source []byte) (bool, func()) {
	ok, shaken, closed := c.takeCircuit([32]byte{rid}, &pass, source)
	if ok {
		shaken()
	}
	return ok, closed
}

// A link is shared: each who opens it holds at most two circuits on it, whichever day's rendezvous
// ID they came by, and all of them together at most 64.
func TestReachCircuitLimitsOfAnInvitation(t *testing.T) {
	t.Parallel()
	c := newRelayClient(nil)
	pass, other := access.PassID{1}, access.PassID{2}
	who := func(i int) []byte { return bytes.Repeat([]byte{byte(i + 1)}, 32) }

	var closers []func()
	for _, rid := range []byte{10, 11} {
		ok, closed := openCircuit(c, rid, pass, who(0))
		if !ok {
			t.Fatalf("circuit by %d of the first caller", rid)
		}
		closers = append(closers, closed)
	}
	if ok, _ := openCircuit(c, 12, pass, who(0)); ok {
		t.Fatal("a third circuit of one caller on one invitation")
	}
	if ok, _ := openCircuit(c, 13, other, who(0)); !ok {
		t.Fatal("the same caller on another invitation")
	}
	closers[0]()
	closers[0]()
	if ok, _ := openCircuit(c, 10, pass, who(0)); !ok {
		t.Fatal("a closed circuit frees one place")
	}
	if ok, _ := openCircuit(c, 10, pass, who(0)); ok {
		t.Fatal("closing twice freed two places")
	}
	// 2 are held; 62 more callers make 64
	for i := 1; i <= maxCircuitsPerInvite-2; i++ {
		ok, closed := openCircuit(c, 10, pass, who(i))
		if !ok {
			t.Fatalf("caller %d: %d circuits are not the limit", i, i+1)
		}
		closers = append(closers, closed)
	}
	if maxCircuitsPerInvite != 64 {
		t.Fatalf("an invitation holds %d circuits", maxCircuitsPerInvite)
	}
	if ok, _ := openCircuit(c, 10, pass, who(200)); ok {
		t.Fatal("a circuit past the limit of the invitation")
	}
	closers[len(closers)-1]()
	if ok, _ := openCircuit(c, 10, pass, who(200)); !ok {
		t.Fatal("a closed circuit makes room for somebody else")
	}
}

// A circuit whose caller the relay does not name (no CONNECT.expect) says nothing about who asks:
// all of them together count as one caller.
func TestReachCircuitsWithoutASource(t *testing.T) {
	t.Parallel()
	c := newRelayClient(nil)
	pass := access.PassID{1}
	for i := 0; i < maxCircuitsPerCaller; i++ {
		if ok, _ := openCircuit(c, 1, pass, nil); !ok {
			t.Fatalf("circuit %d", i)
		}
	}
	if ok, _ := openCircuit(c, 1, pass, nil); ok {
		t.Fatal("callers the relay does not name are not counted")
	}
	if ok, _ := openCircuit(c, 1, pass, bytes.Repeat([]byte{7}, 32)); !ok {
		t.Fatal("a named caller beside them")
	}
}
