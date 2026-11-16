package app_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// ---- fair dice and coin in a call (MSG-DICE-1, docs/protocol/v2/dice.md) --------------------------------------

func diceResults(e *evLog) []app.DiceView {
	var out []app.DiceView
	for _, ev := range e.of("calldice") {
		if ev.Dice != nil && ev.Dice.Phase == "result" {
			out = append(out, *ev.Dice)
		}
	}
	return out
}

func tickAll(w *gWorld, ns []*gNode, id string, d time.Duration) {
	w.clk.off.Add(int64(d))
	for _, n := range ns {
		n.app.TickDice(id, "room")
	}
	w.drain()
}

func diceNodes(t *testing.T, count int) (*gWorld, []*gNode, string, app.GroupCallInfo) {
	t.Helper()
	w, ns, id := team(t, count)
	for _, n := range ns {
		n.app.NoDiceTimers()
	}
	c := roomWithCall(t, w, ns, id)
	return w, ns, id, c
}

// rollThrough moves the clock through the commit window, the settle time and the reveal window.
func rollThrough(w *gWorld, ns []*gNode, id string) {
	tickAll(w, ns, id, 6*time.Second)
	tickAll(w, ns, id, time.Second)
	tickAll(w, ns, id, 4*time.Second)
}

func rollID(i int) string { return fmt.Sprintf("%032x", i) }

func diceWire(id, call, e string) string {
	return `{"v":1,"k":"dice","g":"` + id + `","r":"room","c":"` + call + `","e":` + e + `}`
}

func TestADiceRollIsVerifiedOnEveryNodeOfTheCallWithTheSameNumber(t *testing.T) {
	w, ns, id, c := diceNodes(t, 3)
	logs := make([]*evLog, len(ns))
	for i, n := range ns {
		var stop func()
		logs[i], stop = callEvents(n)
		defer stop()
	}
	if err := ns[0].app.RollDice(context.Background(), id, "room", c.CallID, 20); err != nil {
		t.Fatalf("RollDice: %v", err)
	}
	w.drain()
	rollThrough(w, ns, id)
	var want app.DiceView
	for i, l := range logs {
		rs := diceResults(l)
		if len(rs) != 1 {
			t.Fatalf("node %d saw %d results, want 1: %+v", i, len(rs), l.of("calldice"))
		}
		r := rs[0]
		if !r.Verified || r.Sides != 20 || r.Value < 1 || r.Value > 20 || len(r.Parts) != 3 {
			t.Fatalf("node %d: %+v", i, r)
		}
		if i == 0 {
			want = r
		} else if r.Value != want.Value {
			t.Fatalf("node %d shows %d, node 0 shows %d", i, r.Value, want.Value)
		}
	}
}

func TestADiceRollNeverChangesTheLog(t *testing.T) {
	w, ns, id, c := diceNodes(t, 3)
	size := func(n *gNode) int {
		return historyLen(t, n, gref(id, "room"))*1000 + historyLen(t, n, gref(id, ""))
	}
	before := map[string]int{}
	for _, n := range ns {
		before[n.nodeHex()] = size(n)
	}
	if err := ns[1].app.RollDice(context.Background(), id, "room", c.CallID, 2); err != nil {
		t.Fatal(err)
	}
	w.drain()
	rollThrough(w, ns, id)
	for _, n := range ns {
		if got := size(n); got != before[n.nodeHex()] {
			t.Fatalf("a roll changed the history of %s: %d -> %d", n.nodeHex()[:8], before[n.nodeHex()], got)
		}
		convs, err := n.app.Conversations()
		if err != nil {
			t.Fatal(err)
		}
		for _, cv := range convs {
			if cv.Last != nil && strings.Contains(cv.Last.Text, "fogcall2") {
				t.Fatalf("a roll is the last message of a chat: %+v", cv.Last)
			}
		}
	}
}

func TestARoomWithDiceOffRefusesTheRollAndDropsTheEvents(t *testing.T) {
	w, ns, id, c := diceNodes(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	if err := alice.app.SetRoomSwitch(context.Background(), id, "room", "dice", false); err != nil {
		t.Fatalf("SetRoomSwitch: %v", err)
	}
	w.drain()
	if err := bob.app.RollDice(context.Background(), id, "room", c.CallID, 6); !errors.Is(err, app.ErrDiceSwitchOff) {
		t.Fatalf("RollDice with dice off: %v", err)
	}
	evB, stop := callEvents(bob)
	defer stop()
	sendCallWire(t, w, carol, bob, diceWire(id, c.CallID, `{"ph":"open","i":"`+rollID(1)+`","n":6}`))
	w.drain()
	if got := len(evB.of("calldice")); got != 0 {
		t.Fatalf("a node with dice off drew %d dice events", got)
	}
}

func TestAModifiedClientFloodingDiceDrawsNoMoreThanTheLimits(t *testing.T) {
	w, ns, id, c := diceNodes(t, 3)
	carol, bob := ns[2], ns[1]
	evB, stop := callEvents(bob)
	defer stop()
	for i := 1; i <= 10; i++ {
		sendCallWire(t, w, carol, bob, diceWire(id, c.CallID, `{"ph":"open","i":"`+rollID(i)+`","n":6}`))
	}
	w.drain()
	opens := 0
	for _, ev := range evB.of("calldice") {
		if ev.Dice != nil && ev.Dice.Phase == "open" {
			opens++
		}
	}
	if opens > 1 {
		t.Fatalf("ten opens of one sender drew %d rolls, want at most 1", opens)
	}
}

func TestADiceEventFromANonMemberOfTheCallIsDropped(t *testing.T) {
	w, ns, id := team(t, 3)
	for _, n := range ns {
		n.app.NoDiceTimers()
	}
	c := roomWithCall(t, w, []*gNode{ns[0], ns[1]}, id)
	evB, stop := callEvents(ns[1])
	defer stop()
	sendCallWire(t, w, ns[2], ns[1], diceWire(id, c.CallID, `{"ph":"open","i":"`+rollID(1)+`","n":6}`))
	w.drain()
	if got := len(evB.of("calldice")); got != 0 {
		t.Fatalf("a non-member of the call opened a roll: %+v", evB.of("calldice"))
	}
}

func TestRollDiceRefusesWhatItShould(t *testing.T) {
	w, ns, id, c := diceNodes(t, 3)
	ctx := context.Background()
	if err := ns[0].app.RollDice(ctx, id, "room", c.CallID, 7); !errors.Is(err, app.ErrDiceSides) {
		t.Errorf("7 sides: %v", err)
	}
	if err := ns[0].app.RollDice(ctx, id, "room", "no-such-call", 6); !errors.Is(err, app.ErrNoCall) {
		t.Errorf("another call: %v", err)
	}
	if err := ns[0].app.RollDice(ctx, id, "room", c.CallID, 6); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if err := ns[0].app.RollDice(ctx, id, "room", c.CallID, 6); err == nil {
		t.Error("a second roll of the same sender was allowed")
	}
	if err := ns[1].app.RollDice(ctx, id, "room", c.CallID, 6); err != nil {
		t.Errorf("a second roll in the room: %v", err)
	}
	w.drain()
	if err := ns[2].app.RollDice(ctx, id, "room", c.CallID, 6); !errors.Is(err, app.ErrDiceUnderWay) {
		t.Errorf("a third roll in the room: %v", err)
	}
}

func TestAPersonWhoOnlyWatchesSeesTheResultWithoutTakingPart(t *testing.T) {
	w, ns, id, c := diceNodes(t, 3)
	ns[2].app.SetDiceParticipation(false)
	logs := make([]*evLog, len(ns))
	for i, n := range ns {
		var stop func()
		logs[i], stop = callEvents(n)
		defer stop()
	}
	if err := ns[0].app.RollDice(context.Background(), id, "room", c.CallID, 6); err != nil {
		t.Fatal(err)
	}
	w.drain()
	rollThrough(w, ns, id)
	for i, l := range logs {
		rs := diceResults(l)
		if len(rs) != 1 || !rs[0].Verified || len(rs[0].Parts) != 2 {
			t.Fatalf("node %d: %+v", i, l.of("calldice"))
		}
	}
	if err := ns[2].app.RollDice(context.Background(), id, "room", c.CallID, 6); !errors.Is(err, app.ErrDiceOff) {
		t.Errorf("a node that only watches opened a roll: %v", err)
	}
}

func TestADiceRollIsRefusedAfterTheCallEnds(t *testing.T) {
	w, ns, id, c := diceNodes(t, 2)
	if err := ns[0].app.RollDice(context.Background(), id, "room", c.CallID, 6); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if err := ns[0].app.EndGroupCall(context.Background(), id, "room", c.CallID); err != nil {
		t.Fatalf("EndGroupCall: %v", err)
	}
	w.drain()
	if err := ns[1].app.RollDice(context.Background(), id, "room", c.CallID, 6); !errors.Is(err, app.ErrNoCall) {
		t.Fatalf("a roll in a call that ended: %v", err)
	}
}
