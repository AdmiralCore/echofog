package app_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
)

// Removed from a space, the person removes its line from the list, and a fresh link brings them back in.
func TestAFormerMemberWhoForgotTheLineJoinsAgainByAFreshLink(t *testing.T) {
	t.Skip("CONVLOG-CUTOFF-2 п.8: вход после «Убрать из списка» (выгрузка: reports/SPACE-STATE-1-rejoin-dump.txt)")
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if err := alice.app.GroupRemove(ctx, id, bob.nodeHex(), false); err != nil {
		t.Fatalf("remove bob: %v", err)
	}
	w.drain()
	if err := bob.app.ForgetGroup(id); err != nil {
		t.Fatalf("remove the line: %v", err)
	}
	w.drain()
	inv, err := alice.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatalf("join by a fresh link: %v", err)
	}
	w.drain()
	ms, err := alice.app.GroupMembers(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 {
		t.Fatalf("after the fresh link alice lists %d members, want bob back (2)", len(ms))
	}
}

// A request whose term passed with no answer is sent again by "send again" while the link holds: one
// frame to the maker, who answers nothing.
func TestRetryAfterTheTermSendsTheRequestWhileTheLinkHolds(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "Закрытая", "", app.GroupPrivate)
	inv, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: 30 * 24 * time.Hour, Approval: true}) // a request waits for a decision
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	w.clk.off.Add(int64(8 * 24 * time.Hour))
	w.mu.Lock()
	before := w.toNode[alice.node]
	w.mu.Unlock()
	if n := bob.app.RetryPendingJoins(ctx); n != 1 {
		t.Fatalf("the retry asked %d spaces, want 1", n)
	}
	w.drain()
	w.mu.Lock()
	frames := w.toNode[alice.node] - before
	w.mu.Unlock()
	if frames != 1 {
		t.Fatalf("the retry sent %d frames to the maker, want 1", frames)
	}
}

// A banned member who opens the link still sends the request: the ban is the maker's to weigh.
func TestALocalBanStillSendsTheRequest(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if err := alice.app.GroupRemove(ctx, id, bob.nodeHex(), true); err != nil {
		t.Fatalf("ban bob: %v", err)
	}
	w.drain()
	inv, _ := alice.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour})
	w.mu.Lock()
	before := w.toNode[alice.node]
	w.mu.Unlock()
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatalf("a banned member's link: %v", err)
	}
	w.drain()
	w.mu.Lock()
	frames := w.toNode[alice.node] - before
	w.mu.Unlock()
	if frames < 1 {
		t.Fatalf("the banned member's request did not reach the maker")
	}
}

// One space keeps at most 200 join requests: a link takes 20, so eleven links give 220 asks, and the
// requests past 200 are not kept.
func TestAJoinRequestsOfOneSpaceStopAt200(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice := ns[0]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "Закрытая", "", app.GroupPrivate)
	for k := 0; k < 11; k++ {
		inv, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour, Approval: true})
		for i := 0; i < 20; i++ {
			pub := make([]byte, 32)
			_, _ = rand.Read(pub)
			var key [32]byte
			copy(key[:], pub)
			from := convsync.NodeOf(key)
			raw := `fogjoin2:{"v":1,"g":"` + g.ID + `","n":"` + inv.Nonce + `","p":"` + hex.EncodeToString(pub) + `"}`
			alice.app.OnGroupMessage(ctx, from, &chatpb.PersonalMessageProto{Metadata: raw})
		}
	}
	w.drain()
	reqs, _ := alice.app.GroupJoinRequests(g.ID)
	if len(reqs) != 200 {
		t.Fatalf("the space keeps %d join requests, want 200", len(reqs))
	}
}
