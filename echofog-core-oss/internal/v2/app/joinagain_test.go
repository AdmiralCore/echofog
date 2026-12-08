package app_test

import (
	"context"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/convsync"
)

// eventsSent counts the log events from has sent to the node to.
func (w *gWorld) eventsSent(from *gNode, to [32]byte) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	c := 0
	for _, l := range w.sentLog {
		if l.from == from.node && l.to == to && len(l.pm.GetConvEvent()) > 0 {
			c++
		}
	}
	return c
}

// A request that is put to wait is written in the journal once, with the length of the queue.
func TestAJoinRequestPutToWaitIsWritten(t *testing.T) {
	_, _, ask := asStrangers(t)
	out := journal(t)
	for range joinBurst {
		ask(strangerKey(t))
	}
	late := strangerKey(t)
	ask(strangerKey(t))
	ask(late)
	ask(late)
	got := out.String()
	const line = `msg="delivery: join request queued"`
	if strings.Count(got, line) != 2 || !strings.Contains(got, "waiting=2") {
		t.Fatalf("want a line for each of the two that wait:\n%s", got)
	}
	if strings.Contains(got, hex.EncodeToString(late[:])) {
		t.Fatal("the journal holds a whole key")
	}
}

// A newcomer whose history was lost on the way gets it again for one of the early repeats, and need not
// wait half an hour.
func TestALostHistoryComesWithAnEarlyRepeat(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, bob, ctx := ns[0], ns[1], context.Background()
	id, link := joinGroupOf(t, w, alice)
	lost := true
	w.drop = func(l gLetter) bool { return lost && l.from == alice.node && l.to == bob.node }
	if _, err := bob.app.JoinGroup(ctx, link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	for now := time.Second; now <= 6*time.Minute; now += time.Second {
		w.clk.off.Store(int64(now))
		lost = now < 90*time.Second // the first history, and that of the first repeat if it is due
		bob.app.RetryEarlyJoins(ctx)
		alice.app.ServeJoinQueue(ctx)
		w.drain()
	}
	if info, err := bob.app.GroupInfoOf(id); err != nil || info.Pending {
		t.Fatalf("bob still waits after six minutes (%v)", err)
	}
}

// A key that is not in the group is handed the history four times in ten minutes at most, however often
// it asks; one that is in, once.
func TestHowOftenAKeyIsHandedTheHistory(t *testing.T) {
	w, alice, ask := asStrangers(t)
	pub := strangerKey(t)
	ask(pub)
	node := convsync.NodeOf(pub)
	once := w.eventsSent(alice, node)
	if once == 0 {
		t.Fatal("nothing was handed over")
	}
	for now := 10 * time.Second; now < 10*time.Minute; now += 10 * time.Second {
		w.clk.off.Store(int64(now))
		ask(pub)
	}
	if got := w.eventsSent(alice, node); got != 4*once {
		t.Fatalf("%d events in ten minutes, want %d: four histories", got, 4*once)
	}
}

func TestAMemberWhoAsksAgainWaitsTenMinutes(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, bob, ctx := ns[0], ns[1], context.Background()
	id, link := joinGroupOf(t, w, alice)
	if _, err := bob.app.JoinGroup(ctx, link); err != nil {
		t.Fatal(err)
	}
	var join gLetter
	w.mu.Lock()
	for _, l := range w.sentLog {
		if l.from == bob.node && strings.HasPrefix(l.pm.GetMetadata(), "fogjoin2:") {
			join = l
		}
	}
	w.mu.Unlock()
	w.drain()
	if _, in := memberRoles(t, alice, id)[bob.nodeHex()]; !in {
		t.Fatal("bob is not in")
	}
	before := w.eventsSent(alice, bob.node)
	w.clk.off.Store(int64(2 * time.Minute))
	alice.app.OnGroupMessage(ctx, bob.node, join.pm)
	if got := w.eventsSent(alice, bob.node); got != before {
		t.Fatalf("a member was handed the history again after two minutes: %d events, were %d", got, before)
	}
}
