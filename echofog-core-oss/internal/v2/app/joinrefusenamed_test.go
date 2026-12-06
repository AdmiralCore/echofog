package app_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

const refuseNamedPrefix = "fogjoinno2:"

// refusalsTo counts the refusals of an admission that went to a node.
func refusalsTo(w *gWorld, to *gNode) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, l := range w.sentLog {
		if l.to == to.node && strings.HasPrefix(l.pm.GetMetadata(), refuseNamedPrefix) {
			n++
		}
	}
	return n
}

// lineOf is the group's line as the node lists it.
func lineOf(t *testing.T, n *gNode, id string) (pending bool, ended string, found bool) {
	t.Helper()
	gs, err := n.app.Groups()
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range gs {
		if g.ID == id {
			return g.Pending, g.Ended, true
		}
	}
	return false, "", false
}

// strangerWorld is a group of alice and bob and a third node that is not in it. With banned the third
// was in, left, and the maker banned it before its leaving was heard: the ban never came back to it.
func strangerWorld(t *testing.T, approval, banned bool) (w *gWorld, alice, bob, carol *gNode, id, link string) {
	t.Helper()
	w, ns := newGroupWorld(t, 3)
	alice, bob, carol = ns[0], ns[1], ns[2]
	ctx := context.Background()
	g, err := alice.app.CreateGroup(ctx, "Команда", "рабочий чат", app.GroupPrivate)
	if err != nil {
		t.Fatal(err)
	}
	id = g.ID
	first, err := alice.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bob.app.JoinGroup(ctx, first.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if banned {
		if _, err := carol.app.JoinGroup(ctx, first.Link); err != nil {
			t.Fatal(err)
		}
		w.drain()
		w.drop = func(l gLetter) bool { return l.from == carol.node } // its leaving is not heard
		if err := carol.app.LeaveGroup(ctx, id); err != nil {
			t.Fatal(err)
		}
		w.drain()
		w.drop = nil
		if err := alice.app.GroupRemove(ctx, id, carol.nodeHex(), true); err != nil {
			t.Fatalf("ban: %v", err)
		}
		w.drain()
	}
	inv, err := alice.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour, Approval: approval})
	if err != nil {
		t.Fatal(err)
	}
	return w, alice, bob, carol, id, inv.Link
}

// A banned account to which the ban never came pastes an old link: the maker answers with a refusal,
// and its line says the entry was refused, instead of waiting for ever (JOIN-REFUSE-NAMED-1).
func TestABannedNewcomerIsRefusedAtOnce(t *testing.T) {
	w, alice, _, carol, id, link := strangerWorld(t, false, true)
	ctx := context.Background()
	if _, err := carol.app.JoinGroup(ctx, link); err != nil {
		t.Fatalf("JoinGroup: %v", err)
	}
	w.drain()
	pending, ended, ok := lineOf(t, carol, id)
	if !ok || pending || ended != "refused" {
		t.Fatalf("the line: found %v pending %v ended %q, want a refused line", ok, pending, ended)
	}
	// the refusal says nothing of a ban or of who made it
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, l := range w.sentLog {
		if strings.HasPrefix(l.pm.GetMetadata(), refuseNamedPrefix) {
			low := strings.ToLower(l.pm.GetMetadata())
			if strings.Contains(low, "ban") || strings.Contains(low, alice.nodeHex()) {
				t.Errorf("the refusal %q names a ban or a moderator", l.pm.GetMetadata())
			}
		}
	}
}

// Who is not banned waits as before, however the answer is: no refusal goes out for an approval that waits.
func TestAWaitingNewcomerIsNotRefused(t *testing.T) {
	w, _, _, carol, id, link := strangerWorld(t, true, false)
	ctx := context.Background()
	if _, err := carol.app.JoinGroup(ctx, link); err != nil {
		t.Fatalf("JoinGroup: %v", err)
	}
	w.drain()
	pending, ended, ok := lineOf(t, carol, id)
	if !ok || !pending || ended != "" {
		t.Fatalf("the line: found %v pending %v ended %q, want a pending line", ok, pending, ended)
	}
	if n := refusalsTo(w, carol); n != 0 {
		t.Errorf("%d refusals went to a newcomer that is not banned", n)
	}
}

// A refusal from a key that was not asked, or for another invitation, changes nothing.
func TestAForgedRefusalIsIgnored(t *testing.T) {
	w, alice, bob, carol, id, link := strangerWorld(t, true, false)
	ctx := context.Background()
	if _, err := carol.app.JoinGroup(ctx, link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	good := func(nonce string) *chatpb.PersonalMessageProto {
		return &chatpb.PersonalMessageProto{Metadata: refuseNamedPrefix + `{"v":1,"g":"` + id + `","n":"` + nonce + `"}`}
	}
	invs, err := alice.app.GroupInvites(id)
	if err != nil || len(invs) == 0 {
		t.Fatalf("invitations: %v %v", invs, err)
	}
	var nonce string
	for _, i := range invs {
		if i.Approval {
			nonce = i.Nonce
		}
	}
	carol.app.OnIncoming(ctx, bob.node, good(nonce)) // a member that was not asked
	if pending, ended, _ := lineOf(t, carol, id); !pending || ended != "" {
		t.Fatalf("a refusal of a key that was not asked took effect: pending %v ended %q", pending, ended)
	}
	carol.app.OnIncoming(ctx, alice.node, good("0000")) // the right key, not our invitation
	if pending, ended, _ := lineOf(t, carol, id); !pending || ended != "" {
		t.Fatalf("a refusal of another invitation took effect: pending %v ended %q", pending, ended)
	}
}

// The same key asking again and again is refused once in a while, not every time.
func TestRefusalsToOneKeyAreLimited(t *testing.T) {
	w, _, _, carol, id, link := strangerWorld(t, false, true)
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		if _, err := carol.app.JoinGroup(ctx, link); err != nil {
			t.Fatal(err)
		}
		w.drain()
		if err := carol.app.ForgetGroup(id); err != nil {
			t.Fatal(err)
		}
		w.clk.off.Add(int64(time.Second))
	}
	if n := refusalsTo(w, carol); n != 1 {
		t.Errorf("%d refusals to one key within seconds, want 1", n)
	}
}
