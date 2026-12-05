package app_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
)

// handedTo lists the keys, in order, that n has handed the history of a group to.
func (w *gWorld) handedTo(n *gNode) [][32]byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out [][32]byte
	for _, l := range w.sentLog {
		if l.from == n.node && len(l.pm.GetConvEvent()) > 0 && !slices.Contains(out, l.to) {
			out = append(out, l.to)
		}
	}
	return out
}

// joinGroupOf makes a group of the first node and a link that lets anybody in.
func joinGroupOf(t *testing.T, w *gWorld, alice *gNode) (id, link string) {
	t.Helper()
	ctx := context.Background()
	g, err := alice.app.CreateGroup(ctx, "Команда", "", app.GroupPrivate)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	return g.ID, inv.Link
}

// Thirty newcomers of one link within ten seconds: all of them are let in within three minutes, in
// the order they came.
func TestThirtyNewcomersAtOnceAreAllLetIn(t *testing.T) {
	w, ns := newGroupWorld(t, 31)
	alice, ctx := ns[0], context.Background()
	id, link := joinGroupOf(t, w, alice)
	var asked [][32]byte
	for i, n := range ns[1:] {
		w.clk.off.Store(int64(time.Duration(i) * time.Second / 3))
		if _, err := n.app.JoinGroup(ctx, link); err != nil {
			t.Fatal(err)
		}
		asked = append(asked, n.node)
		w.drain()
	}
	for at := 10 * time.Second; at <= 3*time.Minute; at += 5 * time.Second {
		w.clk.off.Store(int64(at))
		alice.app.ServeJoinQueue(ctx)
		w.drain()
	}
	if got := len(memberRoles(t, alice, id)); got != 31 {
		t.Fatalf("%d members after three minutes, want 31", got)
	}
	var first [][32]byte
	for _, k := range w.handedTo(alice) {
		if slices.Contains(asked, k) {
			first = append(first, k)
		}
	}
	if !slices.Equal(first, asked) {
		t.Fatal("the newcomers were not served in the order they came")
	}
}

// strangers sends alice join messages like the one bob sent, each from a new key.
type strangers struct {
	t     *testing.T
	alice *gNode
	meta  string
}

func (s strangers) key() [32]byte {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		s.t.Fatal(err)
	}
	return [32]byte(pub)
}

func (s strangers) ask(pub [32]byte) {
	s.t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(strings.TrimPrefix(s.meta, "fogjoin2:")), &m); err != nil {
		s.t.Fatal(err)
	}
	m["pub"] = hex.EncodeToString(pub[:])
	raw, err := json.Marshal(m)
	if err != nil {
		s.t.Fatal(err)
	}
	pm := &chatpb.PersonalMessageProto{Metadata: "fogjoin2:" + string(raw)}
	if !s.alice.app.OnGroupMessage(context.Background(), convsync.NodeOf(pub), proto.Clone(pm).(*chatpb.PersonalMessageProto)) {
		s.t.Fatal("not taken for a join message")
	}
}

// asStrangers asks to join once as bob, whose message does not arrive, and takes its form.
func asStrangers(t *testing.T) (*gWorld, *gNode, strangers) {
	t.Helper()
	w, ns := newGroupWorld(t, 2)
	alice, bob := ns[0], ns[1]
	_, link := joinGroupOf(t, w, alice)
	w.drop = joinLettersTo(alice)
	if _, err := bob.app.JoinGroup(context.Background(), link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	for _, l := range w.sentLog {
		if l.from == bob.node && strings.HasPrefix(l.pm.GetMetadata(), "fogjoin2:") {
			return w, alice, strangers{t: t, alice: alice, meta: l.pm.GetMetadata()}
		}
	}
	t.Fatal("no join message")
	return nil, nil, strangers{}
}

func journal(t *testing.T) *journalOut {
	t.Helper()
	out := &journalOut{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(out, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return out
}

const droppedLine = `msg="delivery: join request dropped"`

// The queue of a group takes 128 requests, one place for each key; the one over that is dropped and
// written in the journal.
func TestTheJoinQueueIsBoundedAndTakesAKeyOnce(t *testing.T) {
	_, _, s := asStrangers(t)
	out := journal(t)
	for range 10 {
		s.ask(s.key())
	}
	repeated := s.key()
	for range 300 {
		s.ask(repeated)
	}
	for range 127 {
		s.ask(s.key())
	}
	if n := strings.Count(out.String(), droppedLine); n != 0 {
		t.Fatalf("%d requests dropped with 128 keys waiting", n)
	}
	last := s.key()
	s.ask(last)
	got := out.String()
	if strings.Count(got, droppedLine) != 1 || !strings.Contains(got, "cause=queue-full") {
		t.Fatalf("the request over 128 is not written as dropped:\n%s", got)
	}
	if strings.Contains(got, hex.EncodeToString(last[:])) {
		t.Fatal("the journal holds a whole key")
	}
}

// A request waits ten minutes and no longer.
func TestAJoinRequestThatWaitedTenMinutesIsDropped(t *testing.T) {
	w, alice, s := asStrangers(t)
	for range 10 {
		s.ask(s.key())
	}
	late := s.key()
	s.ask(late)
	out := journal(t)
	w.clk.off.Store(int64(10*time.Minute + time.Second))
	alice.app.ServeJoinQueue(context.Background())
	if got := out.String(); strings.Count(got, droppedLine) != 1 || !strings.Contains(got, "cause=expired") {
		t.Fatalf("no line of the request that waited too long:\n%s", got)
	}
	if slices.Contains(w.handedTo(alice), convsync.NodeOf(late)) {
		t.Fatal("it was served after its time")
	}
}

// A newcomer repeats the request 1, 2 and 4 minutes after the one before (±30 %), and then as before,
// every half hour.
func TestANewcomerRepeatsTheRequestEarly(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, bob, ctx := ns[0], ns[1], context.Background()
	_, link := joinGroupOf(t, w, alice)
	w.drop = joinLettersTo(alice)
	if _, err := bob.app.JoinGroup(ctx, link); err != nil {
		t.Fatal(err)
	}
	var at []time.Duration
	last := time.Duration(0)
	for now := time.Second; now <= 29*time.Minute; now += time.Second {
		w.clk.off.Store(int64(now))
		bob.app.RetryEarlyJoins(ctx)
		w.drain()
		if w.joinsSent(bob) > len(at)+1 {
			at = append(at, now-last)
			last = now
		}
	}
	if len(at) != 3 {
		t.Fatalf("%d early repeats in 29 minutes, want 3", len(at))
	}
	for i, want := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute} {
		if at[i] < want*7/10 || at[i] > want*13/10+time.Second {
			t.Errorf("repeat %d came %v after the one before, want %v ±30 %%", i+1, at[i], want)
		}
	}
	w.clk.off.Store(int64(31 * time.Minute))
	if n := bob.app.RetryDueJoins(ctx); n != 1 {
		t.Fatalf("the half-hourly repeat asked %d groups", n)
	}
}
