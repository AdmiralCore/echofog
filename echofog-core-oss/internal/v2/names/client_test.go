package names

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	pb "github.com/echofog/echofog-core/internal/v2/names/pb"
)

func listLine(key *keys.Signer, device [32]byte, role string) string {
	return fmt.Sprintf("#names v=1 key=%s device=%s node=%s role=%s", base64.RawURLEncoding.EncodeToString(key.Public()),

		base64.RawURLEncoding.EncodeToString(device[:]),
		base64.RawURLEncoding.EncodeToString(append([]byte{9}, device[1:]...)), role)
}

func TestParseListLines(t *testing.T) {
	k := signerOf(t, "names")
	list := "# a comment\n" + listLine(k, [32]byte{1}, "primary") + "\nnoise3://a:1?mask=00\n" +
		listLine(k, [32]byte{2}, "copy") + "\n#names v=2 key=x device=y role=primary\n#names v=1 key=bad device=bad role=copy\n"
	got := ParseList(list)
	require.Len(t, got, 2)
	require.True(t, got[0].Primary)
	require.Equal(t, [32]byte{1}, got[0].Device)
	require.False(t, got[1].Primary)
	require.True(t, k.Public().Equal(got[0].Key))

	many := ""
	for i := byte(1); i <= 6; i++ {
		many += listLine(k, [32]byte{i}, "copy") + "\n"
	}
	require.Len(t, ParseList(many), 4, "at most four lines count")
	require.Empty(t, ParseList("noise3://a:1\n"))
}

// chanEnd is one end of an in-memory names/1 stream.
type chanEnd struct {
	in, out chan frame.Frame
	once    *sync.Once
}

func (p chanEnd) ReadFrame() (frame.Frame, error) {
	f, ok := <-p.in
	if !ok {
		return frame.Frame{}, io.EOF
	}
	return f, nil
}

func (p chanEnd) WriteFrame(typ uint64, _ byte, payload []byte) error {
	p.out <- frame.Frame{Type: typ, Payload: payload}
	return nil
}

func (p chanEnd) SetReadDeadline(time.Time) error { return nil }
func (p chanEnd) CloseWrite() error               { p.once.Do(func() { close(p.out) }); return nil }
func (p chanEnd) Reset(uint64)                    { _ = p.CloseWrite() }

// fakeNet opens a stream to a server in the process, a new session for each: it is the transport the
// node gives (a relay circuit under a throwaway identity).
type fakeNet struct {
	mu    sync.Mutex
	srv   map[[32]byte]*Server
	down  map[[32]byte]bool
	opens int

	unknown bool
	claims  [][]byte // the claims as they were sent
}

func (f *fakeNet) Open(ctx context.Context, line ServerLine) (Stream, func(), error) {
	device := line.Device
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.unknown {
		return nil, nil, ErrServerUnknown
	}
	s := f.srv[device]
	if s == nil || f.down[device] {
		return nil, nil, errors.New("no relay to it")
	}
	f.opens++
	var sid [16]byte
	sid[0], sid[1] = byte(f.opens), byte(f.opens>>8)
	up, down := make(chan frame.Frame, 4), make(chan frame.Frame, 4)
	go s.Handle(ctx, sid, chanEnd{in: up, out: down, once: &sync.Once{}})
	client := chanEnd{in: down, out: up, once: &sync.Once{}}
	return claimRecorder{client, f}, func() { _ = client.CloseWrite() }, nil
}

func newClientWorld(t *testing.T) (*world, *fakeNet, *Client) {
	t.Helper()
	w := newWorld(t, func(c *Config) { c.MaxBits = 4; c.IsRelay = func(n [32]byte) bool { return n == testRelay } })
	net := &fakeNet{srv: map[[32]byte]*Server{w.device: w.srv}, down: map[[32]byte]bool{}}
	c := NewClient(ClientConfig{
		Net: net, KV: newKV(), Now: func() time.Time { return w.now },
		Servers: func() []ServerLine { return []ServerLine{{Key: w.key.Public(), Device: w.device, Primary: true}} },
		IsRelay: func(n [32]byte) bool { return n == testRelay },
	})
	return w, net, c
}

const (
	mnemonicA = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"
	mnemonicB = "legal winner thank year wave sausage worth useful legal winner thank yellow"
)

// holderWithReach is an account with an invitation link of its own.
func holderWithReach(t *testing.T, w *world, mnemonic string) (*keys.Signer, string) {
	t.Helper()
	account, err := identity.FromMnemonic(mnemonic, "")
	require.NoError(t, err)
	var signer *keys.Signer
	require.NoError(t, account.WithSigner(func(s *keys.Signer) error { signer = s; return nil }))
	return signer, reachLink(t, account, w.now)
}

func TestClientRegistersLooksUpAndSearches(t *testing.T) {
	w, net, c := newClientWorld(t)
	alice, reach := holderWithReach(t, w, mnemonicA)

	res, err := c.Send(context.Background(), alice, Wish{Name: "alice", Findable: true, Reach: reach})
	require.NoError(t, err)
	require.Equal(t, StatusOK, res.Status)

	found, err := c.Lookup(context.Background(), "Alice")
	require.NoError(t, err)
	require.True(t, alice.Public().Equal(found.Account))
	require.Equal(t, "alice", found.Name)
	require.Equal(t, reach, found.Reach)

	names, more, err := c.Search(context.Background(), "ali")
	require.NoError(t, err)
	require.False(t, more)
	require.Equal(t, []string{"alice"}, names)
	require.Equal(t, 3, net.opens, "one session for each request")

	_, err = c.Lookup(context.Background(), "nobody")
	require.ErrorIs(t, err, ErrNotFound)
}

func TestClientNotFindableIsNotPublished(t *testing.T) {
	_, _, c := newClientWorld(t)
	bob := signerOf(t, "bob")
	res, err := c.Send(context.Background(), bob, Wish{Name: "bobby", Reach: "a link"})
	require.NoError(t, err)
	require.Equal(t, StatusOK, res.Status, "a reach is not sent with the switch off")
	_, err = c.Lookup(context.Background(), "bobby")
	require.ErrorIs(t, err, ErrNotFound)
}

func TestClientAnswerThatIsNotOKSaysNothing(t *testing.T) {
	w, net, c := newClientWorld(t)
	alice, reach := holderWithReach(t, w, mnemonicA)
	_, err := c.Send(context.Background(), alice, Wish{Name: "alice", Findable: true, Reach: reach})
	require.NoError(t, err)

	net.down[w.device] = true
	_, err = c.Lookup(context.Background(), "alice")
	require.ErrorIs(t, err, ErrUnavailable)
	require.NotErrorIs(t, err, ErrNotFound)

	// no card of that device in the signed list: said as such
	net.unknown = true
	_, err = c.Lookup(context.Background(), "alice")
	require.ErrorIs(t, err, ErrServerUnknown)
}

func TestClientRefusesWhatItCannotTrust(t *testing.T) {
	w, _, c := newClientWorld(t)
	alice, reach := holderWithReach(t, w, mnemonicA)
	_, err := c.Send(context.Background(), alice, Wish{Name: "alice", Findable: true, Reach: reach})
	require.NoError(t, err)

	// the list names another names key: the record is not used
	other := signerOf(t, "other key")
	c.cfg.Servers = func() []ServerLine { return []ServerLine{{Key: other.Public(), Device: w.device, Primary: true}} }
	_, err = c.Lookup(context.Background(), "alice")
	require.ErrorIs(t, err, ErrNotFound)

	// its anchors are not relays of the list in force
	c.cfg.Servers = func() []ServerLine { return []ServerLine{{Key: w.key.Public(), Device: w.device, Primary: true}} }
	c.cfg.IsRelay = func([32]byte) bool { return false }
	_, err = c.Lookup(context.Background(), "alice")
	require.ErrorIs(t, err, ErrNotFound)
}

func TestClientDoesNotTakeAnOlderClaim(t *testing.T) {
	w, _, c := newClientWorld(t)
	alice, reach := holderWithReach(t, w, mnemonicA)
	_, err := c.Send(context.Background(), alice, Wish{Name: "alice", Findable: true, Reach: reach})
	require.NoError(t, err)
	_, err = c.Lookup(context.Background(), "alice")
	require.NoError(t, err)

	// a copy that lags behind answers with an older claim than one already seen
	require.NoError(t, c.remember("alice", uint64(w.now.Unix())+100))
	_, err = c.Lookup(context.Background(), "alice")
	require.ErrorIs(t, err, ErrUnavailable)
}

func TestClientPinsAndChecksAgain(t *testing.T) {
	w, net, c := newClientWorld(t)
	ctx := context.Background()
	alice, reach := holderWithReach(t, w, mnemonicA)
	_, err := c.Send(ctx, alice, Wish{Name: "alice", Findable: true, Reach: reach})
	require.NoError(t, err)
	found, err := c.Lookup(ctx, "alice")
	require.NoError(t, err)

	var node [32]byte
	node[0] = 7
	require.NoError(t, c.Pin(node, found))
	mark, ok := c.Mark(node)
	require.True(t, ok)
	require.Equal(t, "alice", mark.Name)
	require.True(t, mark.Confirmed)

	// no answer: the mark stays
	net.down[w.device] = true
	got, err := c.Check(ctx, node)
	require.ErrorIs(t, err, ErrUnavailable)
	require.Equal(t, CheckSkipped, got)
	mark, _ = c.Mark(node)
	require.True(t, mark.Confirmed)
	net.down[w.device] = false

	// the name leads to another account: nothing is replaced, the mark goes
	w.pass(time.Hour)
	_, err = c.Send(ctx, alice, Wish{Name: "alice", Release: true})
	require.NoError(t, err)
	w.pass(100 * 24 * time.Hour)
	mallory, other := holderWithReach(t, w, mnemonicB)
	_, err = c.Send(ctx, mallory, Wish{Name: "alice", Findable: true, Reach: other})
	require.NoError(t, err)
	got, err = c.Check(ctx, node)
	require.NoError(t, err)
	require.Equal(t, CheckMoved, got)
	mark, _ = c.Mark(node)
	require.False(t, mark.Confirmed)
	_, moved := mark.Shown()
	require.True(t, moved)
	require.True(t, alice.Public().Equal(mark.Account), "the contact keeps its key")
}

func TestClientWeeklyCheckIsOffByDefault(t *testing.T) {
	_, _, c := newClientWorld(t)
	require.False(t, c.Weekly())
	require.NoError(t, c.SetWeekly(true))
	require.True(t, c.Weekly())
}

func TestRenewalIsDue(t *testing.T) {
	now := time.Unix(2_000_000_000, 0)
	require.False(t, RenewalDue(now.Add(-29*24*time.Hour), time.Time{}, now))
	require.True(t, RenewalDue(now.Add(-31*24*time.Hour), time.Time{}, now))
	// the invitation ends soon: a fresh claim goes before it does
	require.True(t, RenewalDue(now.Add(-time.Hour), now.Add(24*time.Hour), now))
	require.False(t, RenewalDue(now.Add(-time.Hour), now.Add(10*24*time.Hour), now))
}

type claimRecorder struct {
	chanEnd
	net *fakeNet
}

func (r claimRecorder) WriteFrame(typ uint64, flags byte, payload []byte) error {
	if m := (&pb.Claim{}); typ == TypeClaim && proto.Unmarshal(payload, m) == nil {
		r.net.mu.Lock()
		r.net.claims = append(r.net.claims, m.GetClaim())
		r.net.mu.Unlock()
	}
	return r.chanEnd.WriteFrame(typ, flags, payload)
}

// A claim that waits in the server's queue keeps its place only if the same bytes are sent again.
func TestAQueuedClaimIsSentAgainAsItWas(t *testing.T) {
	w, net, c := newClientWorld(t)
	ctx := context.Background()
	w.srv.cfg.QueueAfter = 1
	_, err := c.Send(ctx, signerOf(t, "first"), Wish{Name: "first"})
	require.NoError(t, err)

	late := signerOf(t, "late")
	res, err := c.Send(ctx, late, Wish{Name: "later"})
	require.NoError(t, err)
	require.Equal(t, StatusQueued, res.Status)
	w.pass(11 * time.Minute) // past the freshness of a new claim
	res, err = c.Send(ctx, late, Wish{Name: "later"})
	require.NoError(t, err)
	require.Contains(t, []uint32{StatusQueued, StatusOK}, res.Status)
	require.Equal(t, net.claims[1], net.claims[2])

	// another wish is another claim
	_, err = c.Send(ctx, late, Wish{Name: "another"})
	require.NoError(t, err)
	require.NotEqual(t, net.claims[2], net.claims[3])
}

// A claim that never arrived goes stale; the client then signs anew by itself.
func TestAStaleClaimIsSignedAnew(t *testing.T) {
	w, net, c := newClientWorld(t)
	ctx := context.Background()
	alice := signerOf(t, "alice")
	net.down[w.device] = true
	_, err := c.Send(ctx, alice, Wish{Name: "alice"})
	require.ErrorIs(t, err, ErrUnavailable)
	net.down[w.device] = false
	w.pass(time.Hour)
	res, err := c.Send(ctx, alice, Wish{Name: "alice"})
	require.NoError(t, err)
	require.Equal(t, StatusOK, res.Status)

	// accepted: the next one is a new claim, not a repeat
	_, err = c.Send(ctx, alice, Wish{Name: "alice"})
	require.NoError(t, err)
	require.NotEqual(t, net.claims[len(net.claims)-2], net.claims[len(net.claims)-1])
}

// A claim that waits is repeated with the link it was made with only while that is still the link:
// a link that was replaced or revoked must not be published.
func TestAWaitingClaimDoesNotCarryAReplacedLink(t *testing.T) {
	w, net, c := newClientWorld(t)
	ctx := context.Background()
	alice := signerOf(t, "alice")
	net.down[w.device] = true
	send := func(reach string) []byte {
		_, err := c.Send(ctx, alice, Wish{Name: "alice", Findable: true, Reach: reach})
		require.ErrorIs(t, err, ErrUnavailable)
		b, err := c.cfg.KV.Get(pendingKey)
		require.NoError(t, err)
		return b
	}
	first := send("echofog://old")
	require.Equal(t, first, send("echofog://old"))
	var p pending
	require.NoError(t, json.Unmarshal(send("echofog://new"), &p))
	claim, err := OpenClaim(p.Claim)
	require.NoError(t, err)
	require.Equal(t, "echofog://new", claim.Body.GetReach())
}
