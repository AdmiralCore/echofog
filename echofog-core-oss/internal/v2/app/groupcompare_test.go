package app_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// A newcomer does not rely on what is sent to it: after its join it compares logs with the one who
// let it in and with another member, again after a short while, a few times. Here nothing that is
// pushed to it arrives, and nothing it pushes reaches the author of the space.
func TestNewcomerComparesLogsAfterItsJoin(t *testing.T) {
	w, ns := newGroupWorld(t, 3)
	alice, carol, dave := ns[0], ns[1], ns[2]
	ctx := context.Background()
	g, err := alice.app.CreateGroup(ctx, "Команда", "", app.GroupPrivate)
	if err != nil {
		t.Fatal(err)
	}
	join := func(who *gNode) {
		t.Helper()
		inv, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := who.app.JoinGroup(ctx, inv.Link); err != nil {
			t.Fatal(err)
		}
		w.drain()
	}
	join(carol)

	w.drop = func(l gLetter) bool {
		return len(l.pm.GetConvEvent()) > 0 && (l.to == carol.node || l.from == carol.node)
	}
	join(dave)
	if _, err := carol.app.ChatSend(ctx, gref(g.ID, ""), app.SendReq{Text: "только у меня"}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if _, knows := memberRoles(t, carol, g.ID)[dave.nodeHex()]; knows {
		t.Fatal("the stand is wrong: the push reached the newcomer")
	}

	w.clk.off.Add(int64(2 * time.Second))
	carol.app.CompareJoinedLogs(ctx)
	w.drain()
	if _, knows := memberRoles(t, carol, g.ID)[dave.nodeHex()]; !knows {
		t.Fatal("the newcomer did not compare logs: it does not know who came after it")
	}
	page, err := alice.app.ChatHistory(ctx, gref(g.ID, ""), "", 20)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range page.Messages {
		found = found || m.Text == "только у меня"
	}
	if !found {
		t.Fatal("the comparison went one way: the other still lacks what the newcomer holds")
	}

	// it is done a few times and no more
	sent := func() int {
		w.mu.Lock()
		defer w.mu.Unlock()
		n := 0
		for _, l := range w.sentLog {
			if l.from == carol.node {
				n++
			}
		}
		return n
	}
	rounds := 0
	for i := 0; i < 40; i++ {
		before := sent()
		w.clk.off.Add(int64(30 * time.Second))
		carol.app.CompareJoinedLogs(ctx)
		w.drain()
		if sent() > before {
			rounds++
		}
	}
	if rounds == 0 || rounds > 7 {
		t.Fatalf("the newcomer compared %d more times: want a few and then none", rounds)
	}
	before := sent()
	w.clk.off.Add(int64(time.Hour))
	carol.app.CompareJoinedLogs(ctx)
	w.drain()
	if sent() != before {
		t.Fatal("the comparisons never end")
	}
}
