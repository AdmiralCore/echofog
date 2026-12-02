package app_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// A newcomer with no copy of the log writes the join as soon as the invitation arrives. The history
// handed over goes on after the invitation: an earlier leaving of the same account, or a ban lifted
// since, comes later and is ordered after that join. One paste of the link must still be enough, and
// whatever happens to the member afterwards stays final.
func TestRejoinWithoutACopyByAnOlderLink(t *testing.T) {
	for _, sc := range []string{"after leaving", "after a ban was lifted and the copy forgotten"} {
		t.Run(sc, func(t *testing.T) {
			w, ns := newGroupWorld(t, 2)
			alice, bob := ns[0], ns[1]
			ctx := context.Background()
			now := time.Duration(0)
			pass := func(d time.Duration) { now += d; w.clk.off.Store(int64(now)) }
			g, _ := alice.app.CreateGroup(ctx, "Пространство", "", app.GroupPrivate)
			inv, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: 24 * time.Hour})
			if err != nil {
				t.Fatal(err)
			}
			in := func() bool {
				_, onAlice := memberRoles(t, alice, g.ID)[bob.nodeHex()]
				info, err := bob.app.GroupInfoOf(g.ID)
				return onAlice && err == nil && !info.Pending && len(memberRoles(t, bob, g.ID)) == 2
			}
			join := func() {
				t.Helper()
				pass(11 * time.Minute) // the history may be handed to bob again
				if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
					t.Fatal(err)
				}
				w.drain()
			}
			join()
			if !in() {
				t.Fatal("not in at first")
			}
			pass(time.Minute)
			if sc == "after leaving" {
				if err := bob.app.LeaveGroup(ctx, g.ID); err != nil {
					t.Fatal(err)
				}
				w.drain()
				if _, ok := memberRoles(t, alice, g.ID)[bob.nodeHex()]; ok {
					t.Fatal("leaving did not take")
				}
			} else {
				if err := alice.app.GroupRemove(ctx, g.ID, bob.nodeHex(), true); err != nil {
					t.Fatal(err)
				}
				w.drain()
				if err := bob.app.ForgetGroup(g.ID); err != nil {
					t.Fatal(err)
				}
				pass(time.Minute)
				if err := alice.app.GroupUnban(ctx, g.ID, bob.nodeHex()); err != nil {
					t.Fatal(err)
				}
				w.drain()
			}
			join()
			if !in() {
				t.Fatalf("one paste of the link did not bring bob back: alice lists %v", memberRoles(t, alice, g.ID))
			}
			// removed now, with the old history long in the log: bob does not come back by himself
			pass(time.Minute)
			if err := alice.app.GroupRemove(ctx, g.ID, bob.nodeHex(), false); err != nil {
				t.Fatal(err)
			}
			w.drain()
			if _, ok := memberRoles(t, alice, g.ID)[bob.nodeHex()]; ok {
				t.Error("a removed member came back by himself")
			}
		})
	}
}

// A ban that comes and is lifted after the member is in is not old history: even when the word of the
// lifting reaches them, nobody comes back by it.
func TestABanLiftedLaterBringsNobodyBack(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	w.clk.off.Store(int64(time.Minute))
	if err := alice.app.GroupRemove(ctx, id, bob.nodeHex(), true); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if err := alice.app.GroupUnban(ctx, id, bob.nodeHex()); err != nil {
		t.Fatal(err)
	}
	w.drain()
	for _, raw := range alice.eng.Log().Export(convlog.Group(id), 1<<20) {
		bob.app.OnIncoming(ctx, alice.node, &chatpb.PersonalMessageProto{ConvEvent: raw})
	}
	w.drain()
	if got := memberRoles(t, alice, id); len(got) != 1 {
		t.Errorf("alice lists %v, want herself alone", got)
	}
}

// Removed or banned from a space, the person removes its line from the list: the copy is gone, and
// with it the head of their chain. A fresh link brings them back, and what they write from then on is
// shown to the others: it starts a chain at the join that let them in.
func TestRejoinAfterRemovingTheLineIsSeenByTheOthers(t *testing.T) {
	for _, ban := range []bool{false, true} {
		t.Run(fmt.Sprintf("banned %v", ban), func(t *testing.T) {
			w, ns, id := team(t, 2)
			alice, bob := ns[0], ns[1]
			ctx := context.Background()
			c := convlog.Group(id)
			say := func(text string) {
				t.Helper()
				raw, _, err := bob.eng.Log().AppendMessageIn(c, "", text, 0, "", convlog.EventID{}, convlog.EventID{})
				if err != nil {
					t.Fatalf("bob writes %q: %v", text, err)
				}
				if err := bob.eng.Publish(ctx, c, raw); err != nil {
					t.Fatal(err)
				}
				w.drain()
			}
			shown := func() map[string]bool {
				t.Helper()
				msgs, _, err := alice.eng.Log().History(c, "", 100)
				if err != nil {
					t.Fatal(err)
				}
				out := map[string]bool{}
				for _, m := range msgs {
					out[m.Text] = true
				}
				return out
			}
			say("earlier")
			say("before the removal")
			w.clk.off.Add(int64(time.Minute))
			if err := alice.app.GroupRemove(ctx, id, bob.nodeHex(), ban); err != nil {
				t.Fatal(err)
			}
			w.drain()
			if err := bob.app.ForgetGroup(id); err != nil {
				t.Fatalf("remove the line: %v", err)
			}
			w.drain()
			if ban {
				w.clk.off.Add(int64(time.Minute))
				if err := alice.app.GroupUnban(ctx, id, bob.nodeHex()); err != nil {
					t.Fatal(err)
				}
				w.drain()
			}
			w.clk.off.Add(int64(11 * time.Minute)) // the history may be handed to bob again
			inv, err := alice.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
				t.Fatalf("join by a fresh link: %v", err)
			}
			w.drain()
			if got := memberRoles(t, alice, id); len(got) != 2 {
				t.Fatalf("after the fresh link alice lists %v, want bob back", got)
			}
			say("back again")
			if got := shown(); !got["back again"] || !got["before the removal"] {
				t.Fatalf("alice sees %v", got)
			}
		})
	}
}

// The copy of a member who comes back by a fresh link is new, and the roster of their old stay reaches
// it before the removal that ended that stay: for a moment the group reads as open to them. What they
// write in that moment is cut off for good when the removal and the new join arrive, though the send
// said yes. A send there is refused until the join of this link is in the log, or what was sent shows.
func TestAWriteInTheWindowBeforeTheRemovalIsNotLost(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	c := convlog.Group(id)
	ref := app.ChatRef{Kind: app.KindGroup, ID: id}
	for i := 0; i < 3; i++ {
		raw, _, err := bob.eng.Log().AppendMessageIn(c, "", fmt.Sprintf("old %d", i), 0, "", convlog.EventID{}, convlog.EventID{})
		if err != nil {
			t.Fatal(err)
		}
		if err := bob.eng.Publish(ctx, c, raw); err != nil {
			t.Fatal(err)
		}
		w.drain()
	}
	w.clk.off.Add(int64(time.Minute))
	if err := alice.app.GroupRemove(ctx, id, bob.nodeHex(), false); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if err := bob.app.ForgetGroup(id); err != nil {
		t.Fatal(err)
	}
	w.drain()
	w.clk.off.Add(int64(11 * time.Minute))
	inv, err := alice.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	// the history comes in parts: stop where the group first reads as open to bob
	l := bob.eng.Log()
	bl := l.Self()
	for _, raw := range alice.eng.Log().Export(c, 1<<20) {
		bob.app.OnIncoming(ctx, alice.node, &chatpb.PersonalMessageProto{ConvEvent: raw})
		if l.Participant(c, bl) {
			break
		}
	}
	if !l.Participant(c, bl) {
		t.Skip("the group never read as open before the removal here")
	}
	_, sendErr := bob.app.ChatSend(ctx, ref, app.SendReq{Text: "early"})
	for i := 0; i < 3; i++ { // the rest of the history, and what follows from it
		w.drain()
		for _, raw := range alice.eng.Log().Export(c, 1<<20) {
			bob.app.OnIncoming(ctx, alice.node, &chatpb.PersonalMessageProto{ConvEvent: raw})
		}
	}
	w.drain()
	if _, err := bob.app.ChatSend(ctx, ref, app.SendReq{Text: "later"}); err != nil {
		t.Fatalf("a send after the join is applied: %v", err)
	}
	w.drain()
	msgs, _, err := alice.eng.Log().History(c, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, m := range msgs {
		got[m.Text] = true
	}
	if !got["later"] {
		t.Fatalf("alice does not see what bob writes after the join: %v", got)
	}
	if sendErr == nil && !got["early"] {
		t.Fatalf("the send in the window said yes and alice does not see it: %v", got)
	}
	t.Logf("window send: %v; alice sees early=%v", sendErr, got["early"])
}
