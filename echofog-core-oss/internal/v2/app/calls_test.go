package app_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/internal/v2/app"
	v2call "github.com/echofog/echofog-core/internal/v2/call"
	"github.com/echofog/echofog-core/internal/v2/call/callnet"
	callpb "github.com/echofog/echofog-core/internal/v2/call/pb"
	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/call/sigbridge"
	"github.com/echofog/echofog-core/internal/v2/call/v1sig"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/relay"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/require"
)

type fakeSigner struct {
	priv ed25519.PrivateKey
	pub  types.PeerPublicKey
}

func newFakeSigner() *fakeSigner {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	s := &fakeSigner{priv: priv}
	copy(s.pub[:], pub)
	return s
}

func (s *fakeSigner) CreateSignature(d []byte) ([]byte, error) { return ed25519.Sign(s.priv, d), nil }
func (s *fakeSigner) GetMyPubKey() types.PeerPublicKey         { return s.pub }

type noLinks struct{}

func (noLinks) Link(device [32]byte) (route.Link, bool) { return nil, false }

type noSignals struct{}

func (noSignals) SendSignal(to [32]byte, lossy bool, payload []byte) error { return nil }

// callFakeLinks is the session table of the fake host: what paths one member has.
type callFakeLinks struct {
	kinds map[[32]byte]map[mux.PathKind]int
}

// callKindsMu guards the map of callFakeLinks: the transport reads it from its own goroutines while a
// test changes what paths a member has.
var callKindsMu sync.RWMutex

func setCallPaths(kinds map[[32]byte]map[mux.PathKind]int, device [32]byte, paths map[mux.PathKind]int) {
	callKindsMu.Lock()
	defer callKindsMu.Unlock()
	if paths == nil {
		delete(kinds, device)
		return
	}
	kinds[device] = paths
}

func (l callFakeLinks) Link(device [32]byte) (route.Link, bool) {
	callKindsMu.RLock()
	defer callKindsMu.RUnlock()
	k, ok := l.kinds[device]
	if !ok {
		return nil, false
	}
	return callFakeLink{k}, true
}

type callFakeLink struct{ kinds map[mux.PathKind]int }

func (l callFakeLink) PathKinds() map[mux.PathKind]int { return l.kinds }

func (l callFakeLink) SendDatagramVia(mux.PathKind, uint64, []byte) error { return nil }

// fakeCallHost stands for *node.Runtime: a real call transport and no sessions behind it.
type fakeCallHost struct {
	mu       sync.Mutex
	tr       *callnet.Transport
	admit    func([32]byte) bool
	sessions []node.DeviceID
	kinds    map[[32]byte]map[mux.PathKind]int
	route    route.Route
	relays   []relay.Candidate

	directTried map[node.DeviceID]bool
}

// DirectTried says whether a direct path to the device is attempted.
func (h *fakeCallHost) DirectTried(d node.DeviceID) bool { return h.directTried[d] }

func newFakeCallHost() *fakeCallHost { return newFakeCallHostWith(nil) }

func newFakeCallHostWith(kinds map[[32]byte]map[mux.PathKind]int) *fakeCallHost {
	h := &fakeCallHost{kinds: kinds}
	h.tr = callnet.New(callnet.Config{Links: callFakeLinks{kinds}, Signals: noSignals{},
		Route: h.CallRoute})
	return h
}

// CallRoute is the route the fake runtime runs on. The transport asks from its own goroutines.
func (h *fakeCallHost) CallRoute() route.Route {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.route
}

func (h *fakeCallHost) setRoute(r route.Route) {
	h.mu.Lock()
	h.route = r
	h.mu.Unlock()
}

// RelayCandidates are the live sessions a call could be relayed through.
func (h *fakeCallHost) RelayCandidates() []relay.Candidate { return h.relays }

func (h *fakeCallHost) CallTransport() *callnet.Transport { return h.tr }
func (h *fakeCallHost) SetCallAdmit(f func([32]byte) bool) {
	h.mu.Lock()
	h.admit = f
	h.mu.Unlock()
}
func (h *fakeCallHost) admitFn() func([32]byte) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.admit
}
func (h *fakeCallHost) Session(_ context.Context, p node.DeviceID, _ node.DialOpt) (node.Peer, *mux.Session, error) {
	h.mu.Lock()
	h.sessions = append(h.sessions, p)
	h.mu.Unlock()
	return node.Peer{}, nil, nil
}

func newCalls(t *testing.T) (*app.Calls, *fakeCallHost) {
	t.Helper()
	return newCallsWith(t, nil)
}

func newCallsWith(t *testing.T, kinds map[[32]byte]map[mux.PathKind]int) (*app.Calls, *fakeCallHost) {
	t.Helper()
	h := newFakeCallHostWith(kinds)
	s := newFakeSigner()
	c, err := app.NewCalls(app.CallsConfig{Host: h, Signer: s, Self: types.PeerPubKeyToID(s.pub)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Leave() })
	return c, h
}

func TestNewCallsRejectsAnIncompleteConfig(t *testing.T) {
	s := newFakeSigner()
	for name, cfg := range map[string]app.CallsConfig{
		"no host":   {Signer: s},
		"no signer": {Host: newFakeCallHost()},
	} {
		_, err := app.NewCalls(cfg)
		require.ErrorIs(t, err, app.ErrCallConfig, name)
	}
}

func TestCallsBuildsTheManagerOverTheHostTransport(t *testing.T) {
	c, _ := newCalls(t)
	require.NotNil(t, c.Manager())
	require.NotEqual(t, types.PeerID{}, c.Self())
}

func TestJoinGivesTheBridgeOfferAndAdmitsOnlyTheRoom(t *testing.T) {
	c, h := newCalls(t)
	require.Nil(t, h.admitFn(), "outside a call nothing is admitted")

	offer, err := c.Join("invite-secret", "", 8000, "waves")
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(offer, "v=0"), "an SDP offer of the bridge")

	admit := h.admitFn()
	require.NotNil(t, admit, "the room is admitted from the moment it is joined")
	require.False(t, admit([32]byte{9}), "a stranger sends no media")
	snap, ok := c.Manager().Snapshot()
	require.True(t, ok)
	require.Equal(t, c.Self(), snap.Coordinator, "an empty coordinator means this node")

	require.NoError(t, c.Leave())
	require.Nil(t, h.admitFn(), "after leaving no media is admitted")
	_, ok = c.Manager().Snapshot()
	require.False(t, ok)
}

func TestJoinWithABadCoordinatorIsRefused(t *testing.T) {
	c, h := newCalls(t)
	_, err := c.Join("invite-secret", "not-hex", 0, "")
	require.ErrorIs(t, err, app.ErrCallForm, "an invitation out of form does not make this node the coordinator")
	require.Nil(t, h.admitFn())
	_, ok := c.Manager().Snapshot()
	require.False(t, ok)
}

func TestSecondJoinFailsAndKeepsTheRunningCallAdmitted(t *testing.T) {
	c, h := newCalls(t)
	_, err := c.Join("invite", "", 0, "")
	require.NoError(t, err)
	_, err = c.Join("invite", "", 0, "")
	require.Error(t, err, "already in a call")
	require.NotNil(t, h.admitFn(), "the call that is running keeps its admit")
}

func TestNetDropsReadTheTransportCounters(t *testing.T) {
	c, _ := newCalls(t)
	out, in := c.NetDrops()
	require.Zero(t, out)
	require.Zero(t, in)
}

func callPeer(b byte) types.PeerID { return types.PeerID{b, b, b} }

// joinSignalFor builds the call/2 join a member sends to the coordinator, as call.Service would
// hand it to the bridge after verifying it.
func joinSignalFor(t *testing.T, invite string, member types.PeerID) *callpb.CallSignal {
	t.Helper()
	roomID, roomKey := call.DeriveRoom(invite)
	s := newFakeSigner()
	payload := signaling.JoinPayload{
		Profile: tree.PeerNodeProfile{
			PeerID: member, UploadKbps: 8000, MaxRelayChildren: 2,
			RTT: time.Millisecond, LastHeartbeat: time.Now(),
		},
		Proof:    signaling.JoinProof(roomKey, roomID, member),
		KX:       bytes.Repeat([]byte{member[0]}, 32),
		SK:       append([]byte(nil), s.pub[:]...),
		JoinSalt: bytes.Repeat([]byte{member[0]}, 16),
	}
	v1, err := signaling.EncodeSignedSignal(s, signaling.ActionJoin, roomID, member, 1, payload)
	require.NoError(t, err)
	m, err := v1sig.ToPB(v1)
	require.NoError(t, err)
	return m
}

// The v2 manager sends and receives its signals through the bridge, which hands the call layer a
// v1 envelope unsigned: the session that carried it is the authentication (services.md 9.1,
// ЗВ-1). The incoming signals must reach the call layer, for a one-to-one call and for a group.
func TestIncomingSignalsFromTheBridgeReachTheManager(t *testing.T) {
	for _, tc := range []struct {
		name    string
		members []types.PeerID
	}{
		{"one to one", []types.PeerID{callPeer(21)}},
		{"group", []types.PeerID{callPeer(21), callPeer(22), callPeer(23)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, h := newCalls(t)
			_, err := c.Join("invite", "", 8000, "")
			require.NoError(t, err)
			b := sigbridge.New(sigbridge.Config{
				Self: [32]byte(c.Self()),
				Deliver: func(from [32]byte, v1 []byte) {
					h.tr.DeliverSignal(from, v1)
				},
			})
			for _, member := range tc.members {
				b.OnSignal(context.Background(), v2call.Peer{Device: [32]byte(member)},
					joinSignalFor(t, "invite", member), nil)
			}
			snap, ok := c.Manager().Snapshot()
			require.True(t, ok)
			for _, member := range tc.members {
				require.Contains(t, snap.Members, member, "the join did not reach the call layer")
			}
		})
	}
}

// The sender is still checked when the envelope itself is not verified: a hop-local signal that
// names another device is dropped (services.md 9.1, ЗВ-1).
func TestBridgeSignalInAnotherSendersNameIsDropped(t *testing.T) {
	c, h := newCalls(t)
	_, err := c.Join("invite", "", 8000, "")
	require.NoError(t, err)
	b := sigbridge.New(sigbridge.Config{
		Self:    [32]byte(c.Self()),
		Deliver: func(from [32]byte, v1 []byte) { h.tr.DeliverSignal(from, v1) },
	})
	real, claimed := callPeer(31), callPeer(32)
	// The join says sender 32 but arrived over the session with 31.
	b.OnSignal(context.Background(), v2call.Peer{Device: [32]byte(real)},
		joinSignalFor(t, "invite", claimed), nil)
	snap, ok := c.Manager().Snapshot()
	require.True(t, ok)
	require.NotContains(t, snap.Members, claimed, "a signal in another sender's name was trusted")
}

// joinMember puts one more person into the room the way the coordinator learns about them.
func joinMember(t *testing.T, c *app.Calls, h *fakeCallHost, invite string, member types.PeerID) {
	t.Helper()
	b := sigbridge.New(sigbridge.Config{
		Self:    [32]byte(c.Self()),
		Deliver: func(from [32]byte, v1 []byte) { h.tr.DeliverSignal(from, v1) },
	})
	b.OnSignal(context.Background(), v2call.Peer{Device: [32]byte(member)}, joinSignalFor(t, invite, member), nil)
	snap, ok := c.Manager().Snapshot()
	require.True(t, ok)
	require.Contains(t, snap.Members, member, "the member did not reach the call layer")
}

// Path is what the path badge and panel show for a v2 call: the route in effect and whether each
// member is reached directly, through a relay, or not at all (V2-CALLS-1).
func TestPathReportsTheRouteAndTheLinkOfEachMember(t *testing.T) {
	member := callPeer(41)
	kinds := map[[32]byte]map[mux.PathKind]int{[32]byte(member): {mux.PathDirect: 1}}
	c, h := newCallsWith(t, kinds)
	_, err := c.Join("invite", "", 8000, "")
	require.NoError(t, err)
	joinMember(t, c, h, "invite", member)

	p := c.Path()
	require.True(t, p.InCall)
	require.Equal(t, "auto", p.Route)
	require.Len(t, p.Members, 1)
	require.Equal(t, member, p.Members[0].Peer)
	require.Equal(t, "direct", p.Members[0].Link)

	setCallPaths(kinds, [32]byte(member), map[mux.PathKind]int{mux.PathRelay: 1})
	p = c.Path()
	require.Equal(t, "relay", p.Members[0].Link)

	h.setRoute(route.Relay)
	p = c.Path()
	require.Equal(t, "relay", p.Route, "the route the runtime is in is reported")

	setCallPaths(kinds, [32]byte(member), nil)
	p = c.Path()
	require.Equal(t, "none", p.Members[0].Link, "a member without a live path is not called direct")

	require.NoError(t, c.Leave())
	p = c.Path()
	require.False(t, p.InCall)
	require.Empty(t, p.Members)
}

// A relayed link says whether a direct one was attempted: the window may call it a failure only
// then (CALL-RELAY-1).
func TestPathSaysWhetherADirectConnectionWasTried(t *testing.T) {
	tried, untried := callPeer(42), callPeer(43)
	kinds := map[[32]byte]map[mux.PathKind]int{
		[32]byte(tried): {mux.PathRelay: 1}, [32]byte(untried): {mux.PathRelay: 1}}
	c, h := newCallsWith(t, kinds)
	h.directTried = map[node.DeviceID]bool{node.DeviceID(tried): true}
	_, err := c.Join("invite", "", 8000, "")
	require.NoError(t, err)
	joinMember(t, c, h, "invite", tried)
	joinMember(t, c, h, "invite", untried)

	got := map[types.PeerID]bool{}
	for _, m := range c.Path().Members {
		got[m.Peer] = m.DirectTried
	}
	require.Equal(t, map[types.PeerID]bool{tried: true, untried: false}, got)
}

// Relays lists the sessions a call can be relayed through: a connected relay-flagged node, never a
// node that is not a relay or has no live session (V2-CALLS-1).
func TestRelaysListConnectedRelaySessions(t *testing.T) {
	c, h := newCalls(t)
	one, two, three := [32]byte{1}, [32]byte{2}, [32]byte{3}
	h.relays = []relay.Candidate{
		{Device: one, Flags: objects.FlagRelay, Connected: true},
		{Device: two, Flags: objects.FlagRelay, Connected: false},
		{Device: three, Flags: objects.FlagMailbox, Connected: true},
	}
	got := c.Relays()
	require.Len(t, got, 1)
	require.Equal(t, types.PeerID(one), got[0].Peer)
	require.True(t, got[0].Connected)
}
