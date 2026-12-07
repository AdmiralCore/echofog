package node

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/clock"
	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/mux"
	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/service"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/dto"
	coreNode "github.com/echofog/echofog-core/pkg/node"
	"github.com/stretchr/testify/require"
)

// ---- the in-memory network of two stacks in one process ------------------------------------------------

// v2Queue is the listener of one stack: the other stack's dialer pushes carriers into it.
type v2Queue struct {
	ch     chan mux.Carrier
	done   chan struct{}
	once   sync.Once
	closed error
}

func newV2Queue() *v2Queue {
	return &v2Queue{ch: make(chan mux.Carrier, 4), done: make(chan struct{})}
}

func (q *v2Queue) Accept(ctx context.Context) (mux.Carrier, error) {
	select {
	case c := <-q.ch:
		return c, nil
	case <-q.done:
		return nil, q.closed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (q *v2Queue) Addr() net.Addr { return nil }

func (q *v2Queue) Close() error {
	q.once.Do(func() {
		q.closed = errors.New("queue closed")
		close(q.done)
	})
	return nil
}

var _ carrier.Listener = (*v2Queue)(nil)

// v2MemDialer dials through an in-memory carrier into the queue of the other stack.
type v2MemDialer struct {
	rt   *v2node.Runtime
	peer func() *v2Queue
	// byDevice routes by the device being dialled; a network of three or more stacks uses it.
	byDevice func(v2node.DeviceID) *v2Queue
	// onPair sees every carrier pair this dialer makes, so a test can shape the link (loss).
	onPair func(*memcarrier.Pair)
}

func (d v2MemDialer) Session(ctx context.Context, p v2node.DeviceID, opt v2node.DialOpt) (v2node.Peer, *mux.Session, error) {
	var q *v2Queue
	if d.byDevice != nil {
		q = d.byDevice(p)
	}
	if q == nil && d.peer != nil {
		q = d.peer()
	}
	pair := memcarrier.NewQUIC()
	if d.onPair != nil {
		d.onPair(pair)
	}
	if q == nil {
		return v2node.Peer{}, nil, errors.New("no in-memory peer for the device")
	}
	select {
	case q.ch <- pair.Server:
	case <-ctx.Done():
		return v2node.Peer{}, nil, ctx.Err()
	}
	opt.Carrier = pair.Client
	return d.rt.Session(ctx, p, opt)
}

// v2Peer is one desktop facade at protocol 2 with a profile directory of its own.
type v2Peer struct {
	t        *testing.T
	api      *NodeApi
	node     *coreNode.Node
	mnemonic string
	mu       sync.Mutex
	q        *v2Queue
	rt       *v2node.Runtime // the runtime that runs now (mu)
	other    *v2Peer
	// net and all are set when three or more stacks share one process: the dialer then routes by
	// device, and the test directory resolves every node of the net.
	net *v2Net
	all []*v2Peer
	// pmu guards pairs: the in-memory carriers this stack opened, so a test can shape a link.
	pmu   sync.Mutex
	pairs []*memcarrier.Pair
}

// trackPair keeps a carrier this stack opened: a test can then set its loss or latency.
func (p *v2Peer) trackPair(pair *memcarrier.Pair) {
	p.pmu.Lock()
	p.pairs = append(p.pairs, pair)
	p.pmu.Unlock()
}

// setLoss drops this share of the datagrams on every carrier this stack opened (media and
// datagram signals; streams are not affected): a narrow link, as a home router is one.
func (p *v2Peer) setLoss(loss float64) {
	p.pmu.Lock()
	pairs := append([]*memcarrier.Pair(nil), p.pairs...)
	p.pmu.Unlock()
	for _, pair := range pairs {
		pair.SetLoss(loss)
	}
}

func (p *v2Peer) queue() *v2Queue {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.q
}

func (p *v2Peer) dirPeers() []*v2Peer {
	if len(p.all) > 0 {
		return p.all
	}
	return []*v2Peer{p, p.other}
}

func newV2Peer(t *testing.T, name string) *v2Peer {
	t.Helper()
	return newV2PeerAs(t, name, func(api *NodeApi) (string, error) { return api.Register("пароль-"+name, "") })
}

// restoredV2Peer is a peer whose empty data directory is restored from a recovery phrase.
func restoredV2Peer(t *testing.T, name, phrase string) *v2Peer {
	t.Helper()
	return newV2PeerAs(t, name, func(api *NodeApi) (string, error) { return phrase, api.Recover(phrase, "", "пароль-"+name) })
}

func newV2PeerAs(t *testing.T, name string, identify func(*NodeApi) (string, error)) *v2Peer {
	t.Helper()
	return newV2PeerIn(t, name, t.TempDir(), identify)
}

// newV2PeerIn is a peer whose profile lies in root.
func newV2PeerIn(t *testing.T, name, root string, identify func(*NodeApi) (string, error)) *v2Peer {
	t.Helper()
	cfg := config.DefaultConfig("")
	cfg.Protocol = config.ProtocolV2
	cfg.Storage.DatabasePath = filepath.Join(root, "db")
	nd := coreNode.NewNode(context.Background(), cfg, name)
	t.Cleanup(nd.Cancel)
	api := NewNodeApi(nd)
	phrase, err := identify(api)
	require.NoError(t, err)
	p := &v2Peer{t: t, api: api, node: nd, mnemonic: phrase}
	api.v2h = v2Hooks{
		Listen: func(dev *identity.Device) ([]carrier.Listener, []cards.Listener) {
			p.mu.Lock()
			p.q = newV2Queue() // a restart listens again on a fresh queue
			q := p.q
			p.mu.Unlock()
			mask := dev.Masking().Public()
			return []carrier.Listener{q}, []cards.Listener{
				{Suite: objects.SuiteNoise3, Host: "127.0.0.1", Port: 4430, Mask: mask},
				// the camouflaged address that makes the public card (D37); nothing listens on it here
				{Suite: objects.SuiteReality2QUIC, Host: "203.0.113.10", Port: 443, SNI: "example.com", Mask: mask},
			}
		},
		Dialer: func(rt *v2node.Runtime) links.Dialer {
			keepTheClockCheckOffTheNetwork(rt.Clock())
			p.mu.Lock()
			p.rt = rt
			p.mu.Unlock()
			return v2MemDialer{rt: rt, peer: func() *v2Queue { return p.other.queue() },
				onPair: p.trackPair,
				byDevice: func(d v2node.DeviceID) *v2Queue {
					if p.net == nil {
						return nil
					}
					return p.net.queueOf(d)
				}}
		},
		ChatDir:        v2TestDir{p: p},
		AccessListener: func(int, []v2node.AccessMaskKey) (carrier.Listener, error) { return newV2Queue(), nil },
	}
	return p
}

func (p *v2Peer) start() {
	p.t.Helper()
	require.NoError(p.t, p.api.StartNode())
	p.t.Cleanup(p.api.StopNode)

}

// keepTheClockCheckOffTheNetwork runs the D36 clock check once with a cancelled context:
// no request leaves the process and no answer is taken, but the clock's 10-minute gate is
// armed, so a later failed dial (the normal state of these tests, which have no network)
// does not start a real CDN check. Such a check builds the uTLS HTTP client of
// clock.NewHTTPClient and an answered HEAD leaves a keep-alive connection in the
// transport's idle pool; net/http owns its readLoop/writeLoop until IdleConnTimeout, and
// StopNode does not close idle connections, so goleak saw persistConn goroutines under
// utls after the test. The tests must not depend on the network in the first place.
func keepTheClockCheckOffTheNetwork(c v2node.Clock) {
	cc, ok := c.(cdnChecker)
	if !ok {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = cc.MaybeCheckCDN(ctx, true)
}

// cdnChecker is the part of the node's clock the helper above needs: the D36 gate. The
// runtime exposes the clock through the narrow node.Clock interface.
type cdnChecker interface {
	MaybeCheckCDN(ctx context.Context, allL0Failed bool) (clock.Result, error)
}

// noNetwork is the clock's HTTP surface in the test below: it must never be reached by a
// second check.
type noNetwork struct{ calls *atomic.Int32 }

func (n noNetwork) Do(*http.Request) (*http.Response, error) {
	n.calls.Add(1)
	return nil, errors.New("no network in tests")
}

// TestFacadeTestsKeepTheClockCheckOffTheNetwork: after newV2Peer arms the gate, a failed
// dial must not start the D36 check. Without the arming the check runs and, with a live
// network, leaves the utls keep-alive loops that made TestV2Bootstrap flaky (CI-FLAKES5).
func TestFacadeTestsKeepTheClockCheckOffTheNetwork(t *testing.T) {
	var calls atomic.Int32
	c, err := clock.New(clock.Config{
		Endpoints: []string{"https://a.example/", "https://b.example/", "https://c.example/"},
		HTTP:      noNetwork{calls: &calls},
	})
	if err != nil {
		t.Fatal(err)
	}
	keepTheClockCheckOffTheNetwork(c)
	before := calls.Load()

	res, err := c.MaybeCheckCDN(context.Background(), true)
	if err != nil {
		t.Fatalf("MaybeCheckCDN: %v", err)
	}
	if res.Ran {
		t.Fatal("the gate is off: a failed dial in a facade test would start a real CDN check")
	}
	if got := calls.Load(); got != before {
		t.Fatalf("a second check reached the HTTP client: %d calls, %d before", got, before)
	}
}

// wantNode is the node ID AD7 gives: SHA-256 of the algorithm-tagged v1 identity key.
func (p *v2Peer) wantNode() string {
	pub, err := hex.DecodeString(p.api.GetMyPubKey())
	require.NoError(p.t, err)
	require.Len(p.t, pub, 32, "the v1 identity key")
	sum := sha256.Sum256(append([]byte{0x01}, pub...))
	return hex.EncodeToString(sum[:])
}

// v2TestDir is the directory of two stacks in one process: two nodes are too few for the DHT to conclude a
// lookup, so an account is looked up in the records the other stack publishes about itself (device
// list, cards, prekeys), verified as the DHT client would verify them. A hidden node publishes nothing
// (dht.md section 7), so another stack does not find it. What a contact knows of a hidden node (from
// its invitation) is not modelled: no test needs it.
type v2TestDir struct{ p *v2Peer }

func (d v2TestDir) Resolve(_ context.Context, nd [32]byte) (*dht.Resolved, error) {
	for _, q := range d.p.dirPeers() {
		if q == nil {
			continue
		}
		if q.wantNode() != hex.EncodeToString(nd[:]) {
			continue
		}
		q.api.v2l.Lock()
		s := q.api.v2s
		q.api.v2l.Unlock()
		if s == nil {
			return nil, errors.New("not running")
		}
		if q != d.p && s.mode == app.ModeHidden {
			return nil, errors.New("unknown account")
		}
		res := &dht.Resolved{}
		now := time.Now()
		for _, raw := range s.rt.OwnRecords() {
			env, err := objects.Verify(raw, now)
			if err != nil {
				return nil, err
			}
			switch env.Label {
			case objects.LabelDevices:
				if res.Devices, err = objects.VerifyDeviceList(raw, now); err != nil {
					return nil, err
				}
			case objects.LabelCard:
				c, err := objects.VerifyCard(raw, now)
				if err != nil {
					return nil, err
				}
				res.Cards = append(res.Cards, c)
			case objects.LabelPrekeys:
				pk, err := objects.VerifyPrekeys(raw, now)
				if err != nil {
					return nil, err
				}
				res.Prekeys = append(res.Prekeys, pk)
			}
		}
		if res.Devices == nil {
			return nil, errors.New("no device list")
		}
		return res, nil
	}
	return nil, errors.New("unknown account")
}

func newV2Pair(t *testing.T) (*v2Peer, *v2Peer) {
	t.Helper()
	a, b := newV2Peer(t, "a"), newV2Peer(t, "b")
	a.other, b.other = b, a
	a.start()
	b.start()
	return a, b
}

// befriend makes a and b contacts of each other by the standing contact links.
func befriend(t *testing.T, a, b *v2Peer) (aSeesB, bSeesA string) {
	t.Helper()
	st, err := a.api.GetAccessStatus()
	require.NoError(t, err)
	require.NotEmpty(t, st.Link, "a public node has a standing contact link")
	bSeesA, err = b.api.JoinInvite(st.Link)
	require.NoError(t, err)
	st, err = b.api.GetAccessStatus()
	require.NoError(t, err)
	aSeesB, err = a.api.JoinInvite(st.Link)
	require.NoError(t, err)
	return aSeesB, bSeesA
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	require.Eventually(t, f, 30*time.Second, 50*time.Millisecond, what)
}

// ---- the tests --------------------------------------------------------------------------------------------

// Step 1 of TestV2RuntimesPair. T11.7: two runtimes built by the facade alone (StartNode at protocol 2) exchange a message, a file
// and a group event, over a real handshake, the real chat/2 service and the real files/2 service.
func v2StepExchange(t *testing.T, a, b *v2Peer, aSeesB, bSeesA string) {
	require.Equal(t, a.wantNode(), bSeesA, "the node ID is the one the recovery phrase gives (AD7): SHA-256 of the v1 identity key")
	require.Equal(t, b.wantNode(), aSeesB)

	// a message
	var convMu sync.Mutex
	var seen []ChatMessage
	b.api.SubscribeConversations(func(c ConvChange) {
		convMu.Lock()
		seen = append(seen, c.Messages...)
		convMu.Unlock()
	})
	sent, err := a.api.ChatSend(ChatRef{Kind: "dm", ID: aSeesB}, SendRequest{Text: "привет через v2"})
	require.NoError(t, err)
	require.Equal(t, "привет через v2", sent.Text)
	eventually(t, "b gets the message", func() bool {
		convMu.Lock()
		defer convMu.Unlock()
		for _, m := range seen {
			if m.Text == "привет через v2" {
				return true
			}
		}
		return false
	})
	page, err := b.api.ChatHistory(ChatRef{Kind: "dm", ID: bSeesA}, "", 50)
	require.NoError(t, err)
	require.NotEmpty(t, page.Messages)

	// a call invitation (T11.4b) rings at the other side. The invitation is written the way
	// InviteToCall writes it (InviteToCall itself: backends_v2_groupcall_test.go); the call that
	// follows it is checked in v2StepCall below.
	ring := &ringLog{}
	b.api.OnIncomingCall(ring.add)
	_, err = a.api.ChatSend(ChatRef{Kind: "dm", ID: aSeesB}, SendRequest{Text: convlog.CallInvitePrefix + runtimeCall + "/" + runtimeCoord})
	require.NoError(t, err)
	eventually(t, "b is rung", func() bool { return len(ring.all()) > 0 })
	rung := ring.all()
	require.Len(t, rung, 1)
	require.Equal(t, IncomingCall{CallID: runtimeCall, Coordinator: runtimeCoord, From: bSeesA, Timestamp: rung[0].Timestamp}, rung[0])

	// a file: offered, accepted, fetched over files/2, and the sender sees the recipient got it
	var fileMu sync.Mutex
	incoming := map[string]dto.FileTransferDTO{}
	b.api.OnFileTransfer(func(f dto.FileTransferDTO) {
		fileMu.Lock()
		incoming[f.ID] = f
		fileMu.Unlock()
	})
	src := filepath.Join(t.TempDir(), "привет.bin")
	body := make([]byte, 300_000)
	for i := range body {
		body[i] = byte(i * 7)
	}
	require.NoError(t, os.WriteFile(src, body, 0o600))
	out, err := a.api.SendFile(aSeesB, src)
	require.NoError(t, err)
	require.Equal(t, "offered", out.State, "a sent offer is not a delivered file")
	var inID string
	eventually(t, "b is offered the file", func() bool {
		fileMu.Lock()
		defer fileMu.Unlock()
		for id, f := range incoming {
			if f.State == "offered" {
				inID = id
				return true
			}
		}
		return false
	})
	_, err = b.api.AcceptFile(inID)
	require.NoError(t, err)
	eventually(t, "b has the whole file", func() bool {
		f, err := b.api.GetFileTransfer(inID)
		return err == nil && f.State == "done"
	})
	path, err := b.api.FileTransferPath(inID)
	require.NoError(t, err)
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, body, got)
	eventually(t, "a sees that b got it (FilesOnDone -> FileServed)", func() bool {
		f, err := a.api.GetFileTransfer(out.ID)
		return err == nil && f.State == "done"
	})

	// a group event
	var gMu sync.Mutex
	var events []GroupEvent
	b.api.SubscribeGroupEvents(func(e GroupEvent) {
		gMu.Lock()
		events = append(events, e)
		gMu.Unlock()
	})
	g, err := a.api.CreateGroup("Команда", "рабочий чат", "private")
	require.NoError(t, err)
	inv, err := a.api.GroupInviteCreate(g.ID, GroupInviteSpec{Hours: 1})
	require.NoError(t, err)
	_, err = b.api.JoinGroup(inv.Link)
	require.NoError(t, err)
	_, err = a.api.SendGroupMessage(g.ID, "в группе")
	require.NoError(t, err)
	eventually(t, "b gets a group event for the group", func() bool {
		gMu.Lock()
		defer gMu.Unlock()
		for _, e := range events {
			if e.GroupID == g.ID && (e.Kind == "message" || e.Kind == "added") {
				return true
			}
		}
		return false
	})
}

// the invitation of the scenario: its two parts have the form of identifiers, or nothing rings
var (
	runtimeCall  = "call_" + strings.Repeat("1c", 32)
	runtimeCoord = strings.Repeat("a0", 32)
)

// Step 2. A one-to-one call between two desktops of one process: the call layer is up on both,
// the room gathers both sides over the real control session, a voice frame reaches the other end,
// the end is clean, and a call after the other side dropped and came back works too (V2-CALLS-1).
func v2StepCall(t *testing.T, a, b *v2Peer) {
	a.api.v2l.Lock()
	ac, art := a.api.v2s.calls, a.api.v2s.rt
	a.api.v2l.Unlock()
	b.api.v2l.Lock()
	bc, brt := b.api.v2s.calls, b.api.v2s.rt
	b.api.v2l.Unlock()
	require.NotNil(t, ac, "a desktop start brings the call layer up on a")
	require.NotNil(t, bc, "a desktop start brings the call layer up on b")
	require.NotNil(t, art.CallTransport(), "call/2 has a transport on a")
	require.NotNil(t, brt.CallTransport(), "call/2 has a transport on b")

	// The voice frame b receives. The handler is this test's: the media is not decoded here.
	got := make(chan []byte, 4)
	brt.CallTransport().RegisterFastFrameHandler(transport.MediaAudio, func(p []byte, _ types.PeerID) error {
		got <- append([]byte(nil), p...)
		return nil
	})
	// And the voice frame a receives: media must go both ways, or a one-way stream passes.
	back := make(chan []byte, 4)
	art.CallTransport().RegisterFastFrameHandler(transport.MediaAudio, func(p []byte, _ types.PeerID) error {
		back <- append([]byte(nil), p...)
		return nil
	})

	secret := call.NewInviteSecret()
	_, err := a.api.JoinCall(secret, "")
	require.NoError(t, err)
	_, err = b.api.JoinCall(secret, ac.Self().String())
	require.NoError(t, err)
	inCall := func() bool { return a.api.GetCallPath().InCall && b.api.GetCallPath().InCall }
	require.True(t, inCall())
	eventually(t, "each side sees the other in the call", func() bool {
		return rosterHas(a.api.GetCallRoster(), bc.Self().String()) && rosterHas(b.api.GetCallRoster(), ac.Self().String())
	})

	// The path is the live call's: one other member, reached directly over the in-memory session.
	path := a.api.GetCallPath()
	require.Len(t, path.Members, 1)
	require.Equal(t, bc.Self().String(), path.Members[0].Peer)
	require.Equal(t, "direct", path.Members[0].Link)
	require.NotNil(t, a.api.GetCallRelays(), "an empty relay list, not nil")

	voice := []byte("voice-frame-1")
	require.NoError(t, art.CallTransport().SendUnreliableFrame(bc.Self(), transport.MediaAudio, voice))
	select {
	case p := <-got:
		require.Equal(t, voice, p)
	case <-time.After(10 * time.Second):
		t.Fatal("the voice frame did not reach the other desktop")
	}
	voiceBack := []byte("voice-frame-back")
	require.NoError(t, brt.CallTransport().SendUnreliableFrame(ac.Self(), transport.MediaAudio, voiceBack))
	select {
	case p := <-back:
		require.Equal(t, voiceBack, p)
	case <-time.After(10 * time.Second):
		t.Fatal("the voice frame did not reach the other desktop the other way")
	}

	// A clean end.
	require.NoError(t, a.api.LeaveCall())
	require.NoError(t, b.api.LeaveCall())
	eventually(t, "the call is over on both sides", func() bool { return !inCall() })
	require.Empty(t, a.api.GetCallRoster().CallID)

	// The other side drops (the runtime stops as on a network loss) and comes back: the keeper
	// reconnects to the contact, and a new call goes through with a fresh secret and a voice frame.
	bSt, err := b.api.GetAccessStatus()
	require.NoError(t, err)
	require.NotEmpty(t, bSt.Link)
	b.api.stopV2()
	// b comes back with the relay role: its live session on a is a real relay candidate, which
	// GetCallRelays must list; a is not a relay, so b's own candidate must be filtered out.
	b.api.v2h.Roles = []v2node.Role{v2node.RoleRelay}
	require.NoError(t, b.api.startV2())
	_, err = a.api.JoinInvite(bSt.Link) // the reconnect the keeper makes in a real network
	require.NoError(t, err, "a reconnects to the restarted desktop")
	b.api.v2l.Lock()
	bc, brt = b.api.v2s.calls, b.api.v2s.rt
	b.api.v2l.Unlock()
	require.NotNil(t, bc, "the call layer comes back with the runtime")
	eventually(t, "a's live session to b is a relay candidate", func() bool {
		for _, r := range a.api.GetCallRelays() {
			if r.PeerID == bc.Self().String() && r.Connected {
				return true
			}
		}
		return false
	})
	eventually(t, "b has a live session to a", func() bool {
		for _, c := range brt.RelayCandidates() {
			if types.PeerID(c.Device) == ac.Self() && c.Connected {
				return true
			}
		}
		return false
	})
	require.Empty(t, b.api.GetCallRelays(), "a connected session that is not a relay is filtered out")
	got = make(chan []byte, 4)
	brt.CallTransport().RegisterFastFrameHandler(transport.MediaAudio, func(p []byte, _ types.PeerID) error {
		got <- append([]byte(nil), p...)
		return nil
	})

	secret = call.NewInviteSecret()
	_, err = a.api.JoinCall(secret, "")
	require.NoError(t, err, "a second call after the drop")
	_, err = b.api.JoinCall(secret, ac.Self().String())
	require.NoError(t, err)
	eventually(t, "the second call gathers both sides", func() bool {
		return rosterHas(a.api.GetCallRoster(), bc.Self().String()) && rosterHas(b.api.GetCallRoster(), ac.Self().String())
	})
	voice = []byte("voice-frame-2")
	require.NoError(t, art.CallTransport().SendUnreliableFrame(bc.Self(), transport.MediaAudio, voice))
	select {
	case p := <-got:
		require.Equal(t, voice, p)
	case <-time.After(10 * time.Second):
		t.Fatal("the voice frame of the second call did not reach the other desktop")
	}
	require.NoError(t, a.api.LeaveCall())
	require.NoError(t, b.api.LeaveCall())
}

// rosterHas says whether a call roster lists the peer among its other members.
func rosterHas(r dto.CallRosterDTO, peer string) bool {
	for _, m := range r.Members {
		if m == peer {
			return true
		}
	}
	return false
}

// Step 3. L4 of T11.3d: the card a contact answers a knock with is the real one, checked by the real
// objects.VerifyCard, and it reaches the card book; a forged card does not.
func v2StepKnock(t *testing.T, a, b *v2Peer, bSeesA string) {
	before, aBefore := b.api.v2Ingested(), a.api.v2Ingested()
	require.NoError(t, b.api.v2App().Knock(context.Background(), bSeesA))
	eventually(t, "a's card comes back and is ingested", func() bool { return b.api.v2Ingested() > before })
	require.Equal(t, aBefore, a.api.v2Ingested(), "a did not knock, so a took no card")
}

// Step 3. The runtime stops and starts again on the same profile (what the restart for a new mode does): the
// node, the contacts and the data are the same afterwards.
func v2StepStopStart(t *testing.T, a *v2Peer) {
	before := a.wantNode()
	a.api.stopV2()
	require.False(t, a.api.V2Running())
	a.api.stopV2() // twice is harmless
	require.NoError(t, a.api.startV2())
	require.True(t, a.api.V2Running())
	cs, err := a.api.GetContacts()
	require.NoError(t, err)
	require.Len(t, cs, 1)
	st, err := a.api.GetAccessStatus()
	require.NoError(t, err)
	require.NotEmpty(t, st.Link)
	require.Equal(t, before, a.wantNode())
}

// Step 4. The mode saved for the next start applies by a restart of the v2 runtime, without the UI asking
// twice, and the contacts survive it.
func v2StepModeRestart(t *testing.T, a *v2Peer) {
	st, err := a.api.GetAccessStatus()
	require.NoError(t, err)
	require.Equal(t, "public", st.Mode)
	require.NoError(t, a.api.SetAccessMode("hidden"))
	eventually(t, "the runtime runs in hidden mode", func() bool {
		st, err := a.api.GetAccessStatus()
		return err == nil && st.Mode == "hidden" && st.NextMode == "" && a.api.V2Running()
	})
	cs, err := a.api.GetContacts()
	require.NoError(t, err)
	require.Len(t, cs, 1, "the contact is still there after the restart")
}

// Step 5. Sessions in use (a stream is open, as a call or a transfer holds one) are ended when the runtime
// stops or restarts, not left to drain for the 15 s of a GOAWAY (F1 of the T11.7 acceptance, N2).
func v2StepSessionsEnd(t *testing.T, a, b *v2Peer, aSeesB string) {
	_, err := a.api.ChatSend(ChatRef{Kind: "dm", ID: aSeesB}, SendRequest{Text: "сессия открыта"})
	require.NoError(t, err)
	a.api.v2l.Lock()
	rt := a.api.v2s.rt
	a.api.v2l.Unlock()
	eventually(t, "a has a session to b", func() bool {
		for _, ss := range rt.Status().Sessions {
			if ss.Node == v2node.NodeID(b.api.v2s.rt.Status().Node) {
				return true
			}
		}
		return false
	})
	bs := b.api.v2s.rt.Status()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, held, err := rt.Open(ctx, bs.Device, service.Chat, v2node.DialOpt{})
	require.NoError(t, err, "a stream is held open on the session")
	_ = held
	require.Positive(t, sessionGoroutines())
	b.api.StopNode() // so that b cannot dial the new runtime again
	require.NoError(t, a.api.restartV2())
	requireNoSessions(t, "after the restart of a")
	require.True(t, a.api.V2Running())
}

// Two runtimes in one process, one scenario: a test per step would register a profile and a node each, and
// the nodes of one Windows test binary run out of locked memory (memguard).
func TestV2RuntimesPair(t *testing.T) {
	a, b := newV2Pair(t)
	aSeesB, bSeesA := befriend(t, a, b)
	steps := []struct {
		name string
		do   func(t *testing.T)
	}{
		{"message, file and group event", func(t *testing.T) { v2StepExchange(t, a, b, aSeesB, bSeesA) }},
		{"one-to-one call and a call after a drop", func(t *testing.T) { v2StepCall(t, a, b) }},
		{"knock answer carries the real card", func(t *testing.T) { v2StepKnock(t, a, b, bSeesA) }},
		{"stop and restart end the sessions", func(t *testing.T) { v2StepSessionsEnd(t, a, b, aSeesB) }},
		{"stop and start keep identity and data", func(t *testing.T) { v2StepStopStart(t, a) }},
		{"access mode change restarts the runtime", func(t *testing.T) { v2StepModeRestart(t, a) }},
	}
	for _, st := range steps {
		if !t.Run(st.name, st.do) {
			t.FailNow() // the steps build on each other
		}
	}
}

// One runtime on its own: the data directory (AD7), the goroutines after StopNode, and a restart that cannot
// start the new mode (F2 of the T11.7 acceptance).
func TestV2RuntimeSolo(t *testing.T) {
	a := newV2Peer(t, "solo")
	a.other = a
	time.Sleep(100 * time.Millisecond)
	before := runtime.NumGoroutine()
	a.start()
	t.Run("data sits in the v2 directory", func(t *testing.T) {
		dir, err := a.node.V2DataDir()
		require.NoError(t, err)
		require.Equal(t, filepath.Join(filepath.Dir(a.node.Cfg.Storage.DatabasePath), "v2"), dir)
		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		require.NotEmpty(t, entries, "the v2 store is there")
		require.NotEqual(t, filepath.Dir(a.node.Cfg.Storage.DatabasePath), dir)
		require.True(t, a.api.V2Running())
	})
	order := &orderVPN{api: a.api}
	a.api.AttachV2VPN(order)
	t.Run("a failed restart goes back to the old mode", func(t *testing.T) {
		listen := a.api.v2h.Listen
		var broken atomic.Bool
		a.api.v2h.Listen = func(dev *identity.Device) ([]carrier.Listener, []cards.Listener) {
			if broken.Load() {
				return nil, nil // hidden mode cannot start without an address
			}
			return listen(dev)
		}
		broken.Store(true)
		err := a.api.SetAccessMode("hidden")
		require.Error(t, err, "the user is told the new mode did not start")
		require.True(t, a.api.V2Running(), "the runtime runs again, in the old mode")
		st, err := a.api.GetAccessStatus()
		require.NoError(t, err)
		require.Equal(t, "public", st.Mode, "the old mode is saved again")
		broken.Store(false)
	})
	t.Run("stop leaves no goroutines", func(t *testing.T) {
		a.api.StopNode()
		require.Equal(t, []bool{true}, order.seen, "the VPN stopped once, while the v2 runtime still ran (protection, VPN, node)")
		require.False(t, a.api.V2Running())
		require.Eventually(t, func() bool { return runtime.NumGoroutine() <= before+2 }, 15*time.Second, 100*time.Millisecond,
			"goroutines after stop: %d, before start: %d", runtime.NumGoroutine(), before)
	})
}

// Protocol 1 never reaches the v2 stack.
func TestProtocol1DoesNotStartTheV2Stack(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV1)
	require.Error(t, api.startV2(), "startV2 is for protocol 2 only")
	require.False(t, api.V2Running())
	require.Nil(t, api.v2App())
}

// reach opens the session from p to the public node q by q's public card. It stands for the dial the
// runtime itself makes to the card the DHT gives: the in-memory network has no addresses to dial, so
// without it only contacts (whose link dialer is the in-memory one) ever get a session.
func reach(t *testing.T, p, q *v2Peer) {
	t.Helper()
	p.mu.Lock()
	rt := p.rt
	p.mu.Unlock()
	q.mu.Lock()
	qrt := q.rt
	q.mu.Unlock()
	raw, ok := qrt.Cards().Own(objects.ScopePublic)
	require.True(t, ok, "a public node has a public card")
	card, err := objects.VerifyCard(raw, time.Now())
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _, err = p.api.v2h.Dialer(rt).Session(ctx, v2node.DeviceID(card.DeviceID), v2node.DialOpt{Card: card})
	require.NoError(t, err)
}

// Two accounts that are not contacts: a link alone brings the newcomer in, and an approval link brings
// the request to its maker. It tells whether the way between strangers works at all once a dial between
// them works (reach).
func TestV2JoinByLinkBetweenStrangers(t *testing.T) {
	a, b := newV2Pair(t)
	reach(t, b, a)
	joined := func(id string) bool {
		gs, err := b.api.ListGroups()
		if err != nil {
			return false
		}
		for _, g := range gs {
			if g.ID == id && g.MyRole != "" {
				return true
			}
		}
		return false
	}

	// the quick link: no approval
	open, err := a.api.CreateGroup("По ссылке", "", "private")
	require.NoError(t, err)
	quick, err := a.api.GetGroupInvite(open.ID)
	require.NoError(t, err)
	_, err = b.api.JoinGroup(quick)
	require.NoError(t, err)
	eventually(t, "quick link: b is in", func() bool { return joined(open.ID) })
	eventually(t, "quick link: a counts both", func() bool {
		ms, err := a.api.ListGroupMembers(open.ID)
		return err == nil && len(ms) == 2
	})

	// the approval link: a request, a decision, then in
	ask, err := a.api.CreateGroup("По заявкам", "", "private")
	require.NoError(t, err)
	inv, err := a.api.GroupInviteCreate(ask.ID, GroupInviteSpec{Hours: 1, Approval: true})
	require.NoError(t, err)
	_, err = b.api.JoinGroup(inv.Link)
	require.NoError(t, err)
	eventually(t, "approval link: the request reaches a", func() bool {
		rs, err := a.api.GroupJoinRequests(ask.ID)
		return err == nil && len(rs) == 1 && rs[0].PeerID == b.wantNode()
	})
	require.False(t, joined(ask.ID), "nobody is in before the decision")
	require.NoError(t, a.api.GroupJoinDecide(ask.ID, b.wantNode(), true))
	eventually(t, "approval link: b is in after the decision", func() bool { return joined(ask.ID) })
}

// A hidden node publishes no records (dht.md section 7), so a stranger who holds its group link cannot
// reach it: the newcomer waits, is told until when, and nothing arrives at the owner. The wait shows as
// a wait, not as a chat that does not exist.
func TestV2JoinByLinkToAHiddenOwner(t *testing.T) {
	a, b := newV2Pair(t)
	require.NoError(t, a.api.SetAccessMode("hidden"))
	eventually(t, "a runs in hidden mode", func() bool {
		st, err := a.api.GetAccessStatus()
		return err == nil && st.Mode == "hidden" && st.NextMode == "" && a.api.V2Running()
	})
	g, err := a.api.CreateGroup("Скрытый", "", "private")
	require.NoError(t, err)
	link, err := a.api.GetGroupInvite(g.ID)
	require.NoError(t, err)

	// why nobody reaches it: it has no public card, and the directory a stranger asks knows nothing
	a.mu.Lock()
	art := a.rt
	a.mu.Unlock()
	_, public := art.Cards().Own(objects.ScopePublic)
	require.False(t, public, "a hidden node has no public card")
	raw, err := hex.DecodeString(a.wantNode())
	require.NoError(t, err)
	_, err = v2TestDir{p: b}.Resolve(context.Background(), [32]byte(raw))
	require.Error(t, err, "a stranger's lookup finds no records of a hidden node")

	got, err := b.api.JoinGroup(link)
	require.NoError(t, err)
	require.Empty(t, got.MyRole)
	require.Greater(t, got.PendingUntil, time.Now().Unix(), "the newcomer is told until when the request is repeated")
	require.Never(t, func() bool {
		ms, err := a.api.ListGroupMembers(g.ID)
		return err != nil || len(ms) != 1
	}, 3*time.Second, 100*time.Millisecond, "nobody reaches a hidden node")
	gs, err := b.api.ListGroups()
	require.NoError(t, err)
	require.Len(t, gs, 1)
	require.Empty(t, gs[0].MyRole)
	require.Equal(t, got.PendingUntil, gs[0].PendingUntil)
	_, err = b.api.ChatHistory(ChatRef{Kind: "group", ID: g.ID}, "", 20)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "Такого чата нет")
}

// sessionGoroutines counts the goroutines of live sessions: the mux loops, the GoAway waiting for a drain.
func sessionGoroutines() int {
	buf := make([]byte, 4<<20)
	buf = buf[:runtime.Stack(buf, true)]
	n := 0
	for _, g := range strings.Split(string(buf), "\n\n") {
		if strings.Contains(g, "internal/v2/mux.(*Session)") || strings.Contains(g, "internal/v2/session.(*Established).GoAway") ||
			strings.Contains(g, "internal/v2/node.(*Runtime).pathHooks") {
			n++
		}
	}
	return n
}

func requireNoSessions(t *testing.T, what string) {
	t.Helper()
	require.Eventually(t, func() bool { return sessionGoroutines() == 0 }, 5*time.Second, 50*time.Millisecond,
		"%s: %d session goroutines are still running", what, sessionGoroutines())
}

// orderVPN records whether the v2 runtime still ran when the VPN was stopped: StopNode takes the protection
// down first, then the VPN, then the node (T10.6b: a stopped runtime cannot lift the kill switch).
type orderVPN struct {
	fakeVPN
	api  *NodeApi
	seen []bool
}

func (o *orderVPN) VPNStop() error {
	o.seen = append(o.seen, o.api.V2Running())
	return nil
}
