package app_test

// A link lets a newcomer in through whoever of those it names is there, not through its maker alone.

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// away cuts the nodes off: nothing goes to them or comes from them.
func away(ns ...*gNode) func(gLetter) bool {
	return func(l gLetter) bool {
		for _, n := range ns {
			if l.to == n.node || l.from == n.node {
				return true
			}
		}
		return false
	}
}

func adminLink(t *testing.T, w *gWorld, maker *gNode, id string, uses uint32) app.GroupInvite {
	t.Helper()
	inv, err := maker.app.GroupInviteCreate(context.Background(), id, app.InviteSpec{TTL: 24 * time.Hour, Uses: uses})
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	return inv
}

// A link without approval is refused by its maker only: a refusal of anybody else leaves the wait.
func TestARefusalOfAnotherThanTheMakerDoesNotEndAnOpenLink(t *testing.T) {
	w, ns, id := adminTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	inv := adminLink(t, w, bob, id, 0)
	w.drop = away(alice, bob)
	ctx := context.Background()
	if _, err := carol.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	refuse := &chatpb.PersonalMessageProto{Metadata: `fogjoinno2:{"v":1,"g":"` + id + `","n":"` + inv.Nonce + `"}`}
	carol.app.OnGroupMessage(ctx, alice.node, refuse)
	if pending, ended, _ := lineOf(t, carol, id); !pending || ended != "" {
		t.Fatalf("pending %v, ended %q after the refusal of the creator", pending, ended)
	}
	carol.app.OnGroupMessage(ctx, bob.node, refuse)
	if pending, ended, _ := lineOf(t, carol, id); pending || ended != "refused" {
		t.Fatalf("pending %v, ended %q after the refusal of the maker", pending, ended)
	}
}

func TestTheCreatorLetsInWhenTheMakerIsAway(t *testing.T) {
	w, ns, id := adminTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	inv := adminLink(t, w, bob, id, 0)
	w.drop = away(bob)
	if _, err := carol.app.JoinGroup(context.Background(), inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if _, in := memberRoles(t, alice, id)[carol.nodeHex()]; !in {
		t.Fatalf("the creator is there and the newcomer is not in: %v", memberRoles(t, alice, id))
	}
	g, err := carol.app.GroupInfoOf(id)
	if err != nil || g.Pending {
		t.Fatalf("the newcomer still waits: %+v, %v", g, err)
	}
}

// Both of those asked hand the history over; the one-time link is used once.
func TestAOneTimeLinkAnsweredByTwoLetsInOnce(t *testing.T) {
	w, ns, id := adminTeam(t, 4)
	alice, bob, carol, dave := ns[0], ns[1], ns[2], ns[3]
	ctx := context.Background()
	inv := adminLink(t, w, bob, id, 1)
	if _, err := carol.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if toMaker, toCreator := w.joinsSentTo(carol, bob), w.joinsSentTo(carol, alice); toMaker != 1 || toCreator != 1 {
		t.Fatalf("join messages: %d to the maker, %d to the creator, want 1 and 1", toMaker, toCreator)
	}
	for _, n := range []*gNode{alice, bob} {
		if got := memberRoles(t, n, id); len(got) != 3 || got[carol.nodeHex()] == "" {
			t.Fatalf("members %v, want the newcomer once", got)
		}
	}
	if _, err := dave.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if got := memberRoles(t, alice, id); got[dave.nodeHex()] != "" {
		t.Fatalf("a used link let another in: %v", got)
	}
}

func TestARevokedLinkLetsNobodyInWhoeverIsAsked(t *testing.T) {
	w, ns, id := adminTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	inv := adminLink(t, w, bob, id, 0)
	if err := alice.app.GroupInviteRevoke(ctx, id, inv.Nonce); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if _, err := carol.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	for _, n := range []*gNode{alice, bob} {
		if got := memberRoles(t, n, id); got[carol.nodeHex()] != "" {
			t.Fatalf("a revoked link let in: %v", got)
		}
	}
}

func TestTheLineSaysThatNobodyWhoMayLetInIsThere(t *testing.T) {
	w, ns, id := adminTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	inv := adminLink(t, w, bob, id, 0)
	w.drop = away(alice, bob)
	state := chat.StateWaiting
	w.outbox = func([16]byte) (chat.State, bool) { return state, true }
	if _, err := carol.app.JoinGroup(context.Background(), inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	line := func() app.GroupInfo {
		g, err := carol.app.GroupInfoOf(id)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	if g := line(); !g.Pending || g.PendingNobody {
		t.Fatalf("just asked: %+v", g)
	}
	w.clk.off.Store(int64(10 * time.Second))
	if g := line(); !g.Pending || !g.PendingNobody {
		t.Fatalf("nothing arrived in 10 s: %+v", g)
	}
	state = chat.StateDelivered
	if g := line(); g.PendingNobody {
		t.Fatalf("the request arrived: %+v", g)
	}
}
