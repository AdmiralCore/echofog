package app_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// The line of a group this node was removed from says so, instead of waiting to be let in: it is not
// a pending request. It stays in the list until the person removes it from there.
func TestARemovedMemberSeesTheSpaceAsEnded(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if err := alice.app.GroupRemove(ctx, id, bob.nodeHex(), false); err != nil {
		t.Fatalf("remove bob: %v", err)
	}
	w.drain()
	line := groupLine(t, bob, id)
	if line.Ended != "removed" || line.Pending {
		t.Fatalf("bob's line after the removal: %+v, want ended (removed), not pending", line)
	}
	if err := bob.app.ForgetGroup(id); err != nil {
		t.Fatalf("remove it from the list: %v", err)
	}
	if _, ok := groupLineOK(bob, id); ok {
		t.Fatal("the ended space is still listed after it was removed from the list")
	}
}

// A banned member who opens the link asks anyway: the request goes to the maker, who answers nothing (AD20)
// and decides by its own log. Until the term is over the request is pending; after it, the banned line
// says so, because this node's own log still holds the ban.
func TestABannedMemberAsksByTheLinkAndIsToldOfTheBanAfterTheTerm(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if err := alice.app.GroupRemove(ctx, id, bob.nodeHex(), true); err != nil {
		t.Fatalf("ban bob: %v", err)
	}
	w.drain()
	if line := groupLine(t, bob, id); line.Ended != "banned" || line.Pending {
		t.Fatalf("bob's line after the ban: %+v, want ended (banned)", line)
	}
	inv, err := alice.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	base := w.toNode[bob.node]
	w.mu.Unlock()
	info, err := bob.app.JoinGroup(ctx, inv.Link)
	if err != nil {
		t.Fatalf("a banned member's request did not go: %v", err)
	}
	w.drain()
	w.mu.Lock()
	replies := w.toNode[bob.node] - base
	w.mu.Unlock()
	if replies != 0 {
		t.Fatalf("the maker answered a banned member's request with %d frames, want none", replies)
	}
	if !info.Pending {
		t.Fatalf("the request is not pending: %+v", info)
	}
	// no answer for the whole term, and our own log still holds the ban: the line says so
	w.clk.off.Add(int64(8 * 24 * time.Hour))
	if line := groupLine(t, bob, id); line.Ended != "banned" || line.Pending {
		t.Fatalf("bob's line after the term: %+v, want ended (banned)", line)
	}
}

func groupLine(t *testing.T, n *gNode, id string) app.GroupInfo {
	t.Helper()
	line, ok := groupLineOK(n, id)
	if !ok {
		t.Fatalf("%s: the space is not in the list", id)
	}
	return line
}

func groupLineOK(n *gNode, id string) (app.GroupInfo, bool) {
	list, err := n.app.Groups()
	if err != nil {
		return app.GroupInfo{}, false
	}
	for _, g := range list {
		if g.ID == id {
			return g, true
		}
	}
	return app.GroupInfo{}, false
}
