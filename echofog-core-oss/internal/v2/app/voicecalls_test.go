package app_test

import (
	"context"
	"encoding/hex"
	"slices"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// The roster of a voice room as the calls of the room tell it lists those who announced the call and
// did not leave, as long as they go on announcing it and may still be in the room.
func TestCallVoiceRoomsListOnlyThoseStillInTheRoom(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	if _, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{ID: "room", Name: "Комната", Voice: true}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	rooms := app.NewCallVoiceRooms(func() *app.App { return alice.app })
	node := func(n *gNode) string { return hex.EncodeToString(n.node[:]) }
	want := func(what string, who ...*gNode) {
		t.Helper()
		var ids, got []string
		for _, n := range who {
			ids = append(ids, node(n))
		}
		for _, m := range rooms.Roster(id, "room") {
			got = append(got, m.Node)
		}
		slices.Sort(ids)
		if !slices.Equal(got, ids) {
			t.Fatalf("%s: listed %v, want %v", what, got, ids)
		}
	}
	want("nobody has called yet")

	c, err := alice.app.StartRoomCall(ctx, id, "room")
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	keep := func(ns ...*gNode) {
		t.Helper()
		for _, n := range ns {
			if err := n.app.KeepGroupCallAlive(ctx, id, "room", c.CallID, c.Coordinator); err != nil {
				t.Fatal(err)
			}
		}
		w.drain()
	}
	keep(bob, carol)
	want("all three are in", alice, bob, carol)

	// removed from the space without a word of leaving
	if err := alice.app.GroupRemove(ctx, id, node(carol), false); err != nil {
		t.Fatal(err)
	}
	w.drain()
	want("a removed member is not listed", alice, bob)

	// bob goes silent (his node is gone): the call goes on with alice, and he drops off the list
	w.clk.off.Add(int64(100 * time.Second))
	keep(alice)
	want("a member heard of 100 s ago is still in", alice, bob)
	w.clk.off.Add(int64(100 * time.Second))
	keep(alice)
	want("a member silent for longer than a call lives is not listed", alice)

	if got := app.NewCallVoiceRooms(func() *app.App { return nil }).Roster(id, "room"); len(got) != 0 {
		t.Fatalf("an app that is not there lists %v", got)
	}
}
