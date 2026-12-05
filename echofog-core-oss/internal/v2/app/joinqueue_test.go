package app_test

import (
	"context"
	"encoding/hex"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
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

// asStrangers makes a group of alice with a link; ask hands alice the join message of an account.
func asStrangers(t *testing.T) (w *gWorld, alice *gNode, ask func([32]byte)) {
	t.Helper()
	w, ns := newGroupWorld(t, 1)
	alice = ns[0]
	ctx := context.Background()
	g, err := alice.app.CreateGroup(ctx, "По ссылке", "", app.GroupPrivate)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	return w, alice, func(pub [32]byte) { askAs(t, alice, g.ID, inv.Nonce, pub) }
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
	_, _, ask := asStrangers(t)
	out := journal(t)
	for range joinBurst {
		ask(strangerKey(t))
	}
	repeated := strangerKey(t)
	for range 300 {
		ask(repeated)
	}
	for range 127 {
		ask(strangerKey(t))
	}
	if n := strings.Count(out.String(), droppedLine); n != 0 {
		t.Fatalf("%d requests dropped with 128 keys waiting", n)
	}
	last := strangerKey(t)
	ask(last)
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
	w, alice, ask := asStrangers(t)
	for range joinBurst {
		ask(strangerKey(t))
	}
	late := strangerKey(t)
	ask(late)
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

// A member whose request waits, and who is removed before the turn comes, is asked about as one who
// writes after the removal: a link with approval gives no history, and takes no turn of the others.
func TestAMemberRemovedWhileWaitingNeedsApprovalAgain(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, bob, ctx := ns[0], ns[1], context.Background()
	g, err := alice.app.CreateGroup(ctx, "По заявкам", "", app.GroupPrivate)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour, Approval: true})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if err := alice.app.GroupJoinDecide(ctx, g.ID, bob.nodeHex(), true); err != nil {
		t.Fatal(err)
	}
	w.drain()
	w.clk.off.Store(int64(20 * time.Minute))
	for range joinBurst {
		askAs(t, alice, g.ID, plain.Nonce, strangerKey(t))
	}
	askAs(t, alice, g.ID, inv.Nonce, bob.pub) // a member that lost its copy: it waits
	next := strangerKey(t)
	askAs(t, alice, g.ID, plain.Nonce, next)
	w.drain()
	if err := alice.app.GroupRemove(ctx, g.ID, bob.nodeHex(), false); err != nil {
		t.Fatal(err)
	}
	w.drain()
	events := func() (n int) {
		w.mu.Lock()
		defer w.mu.Unlock()
		for _, l := range w.sentLog {
			if l.from == alice.node && l.to == bob.node && len(l.pm.GetConvEvent()) > 0 {
				n++
			}
		}
		return n
	}
	before := events()
	// room for one hand-over: it goes to the newcomer behind
	w.clk.off.Store(int64(20*time.Minute + 7*time.Second))
	alice.app.ServeJoinQueue(ctx)
	w.drain()
	if n := events() - before; n != 0 {
		t.Fatalf("%d events of the log went to the removed one", n)
	}
	if reqs, err := alice.app.GroupJoinRequests(g.ID); err != nil || len(reqs) != 1 || reqs[0].Node != bob.nodeHex() {
		t.Fatalf("no request for approval: %+v, %v", reqs, err)
	}
	if !slices.Contains(w.handedTo(alice), convsync.NodeOf(next)) {
		t.Fatal("the one behind lost the turn")
	}
}
