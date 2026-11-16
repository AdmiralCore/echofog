package app_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/call/dice"
)

// ---- the dice and the node itself: who is fresh, and whether the node was in trouble (dice.md 7.6, 7.7) ---------
//
// The app is built the way the runtime builds it: Config has no MemberFresh and no Impaired, so these tests are about
// what the node supplies by itself.

// laterJoin makes a group of the first three nodes, lets the fourth in `gap` later, and returns the world.
func laterJoin(t *testing.T, gap time.Duration) (*gWorld, []*gNode, string) {
	t.Helper()
	w, ns := newGroupWorld(t, 4)
	ctx := context.Background()
	g, err := ns[0].app.CreateGroup(ctx, "Команда", "рабочий чат", app.GroupPrivate)
	if err != nil {
		t.Fatal(err)
	}
	join := func(n *gNode) {
		inv, err := ns[0].app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: 2 * time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := n.app.JoinGroup(ctx, inv.Link); err != nil {
			t.Fatal(err)
		}
		w.drain()
	}
	join(ns[1])
	join(ns[2])
	w.clk.off.Add(int64(gap))
	join(ns[3])
	return w, ns, g.ID
}

func TestTheNodeKnowsByItselfWhoJoinedLatelyInAnOldGroup(t *testing.T) {
	w, ns, id := laterJoin(t, 11*time.Minute)
	alice, bob, dave := ns[0], ns[1], ns[3]
	// by alice's own copy: dave is new in a group that was old; bob joined with the group, in a minute-old group
	if !alice.app.MemberFreshNow(id, dave.node) {
		t.Error("alice: a member who joined a minute ago in an old group is not fresh")
	}
	if alice.app.MemberFreshNow(id, bob.node) {
		t.Error("alice: a member who joined in the first minute of a new group is fresh")
	}
	if alice.app.MemberFreshNow(id, [32]byte{9}) {
		t.Error("alice: a stranger is fresh")
	}
	// dave knows about himself: he joined lately, and the group was old
	if !dave.app.MemberFreshNow(id, dave.node) {
		t.Error("dave: does not know that he is new")
	}
	// bob learnt of dave as he joined, and was in the group before
	if !bob.app.MemberFreshNow(id, dave.node) {
		t.Error("bob: dave is not fresh")
	}
	// ten minutes pass: nobody is fresh
	w.clk.off.Add(int64(10*time.Minute + time.Second))
	for _, n := range ns {
		if n.app.MemberFreshNow(id, dave.node) {
			t.Errorf("%s: dave is still fresh after ten minutes", n.nodeHex()[:8])
		}
	}
}

func TestANodeInTroubleSaysSoOnlyForTheTimeItWas(t *testing.T) {
	w, ns, _ := laterJoin(t, time.Minute)
	n := ns[0]
	start := w.clk.Now()
	if n.app.ImpairedSince(start) {
		t.Fatal("a node that was never in trouble is in trouble")
	}
	n.app.SampleTrouble(false, "wifi", 5)
	if n.app.ImpairedSince(start) {
		t.Fatal("a first look is no change")
	}
	w.clk.off.Add(int64(5 * time.Second))
	n.app.SampleTrouble(false, "lte", 5) // another network
	if !n.app.ImpairedSince(start) {
		t.Fatal("another network is not trouble")
	}
	if n.app.ImpairedSince(w.clk.Now().Add(time.Second)) {
		t.Fatal("trouble that came before a roll counts for it")
	}
	w.clk.off.Add(int64(time.Minute))
	m := w.clk.Now()
	n.app.SampleTrouble(true, "lte", 5) // the wall clock jumped: a sleep
	if !n.app.ImpairedSince(m) {
		t.Fatal("a sleep is not trouble")
	}
	w.clk.off.Add(int64(time.Minute))
	m = w.clk.Now()
	n.app.SampleTrouble(false, "lte", 9)
	n.app.SampleTrouble(false, "lte", 5) // 9 -> 5: more than a third of the sessions are gone
	if !n.app.ImpairedSince(m) {
		t.Fatal("losing a third of the sessions is not trouble")
	}
	w.clk.off.Add(int64(time.Minute))
	m = w.clk.Now()
	n.app.SampleTrouble(false, "lte", 5)
	n.app.SampleTrouble(false, "lte", 4)
	if n.app.ImpairedSince(m) {
		t.Fatal("losing one session of five is trouble")
	}
}

// ghost is an account that commits to a roll from outside: it opted out, so its own node never commits, and a test
// writes its messages by hand.
type ghost struct {
	t        *testing.T
	w        *gWorld
	n        *gNode
	ctx      dice.Ctx
	opener   dice.ID
	roll     dice.RollID
	sides    int
	secret   [32]byte
	commitTo []*gNode
}

func (g *ghost) send(to *gNode, ev dice.Event) {
	g.t.Helper()
	sendCallWire(g.t, g.w, g.n, to, `{"v":1,"k":"dice","g":"`+g.ctx.G+`","r":"`+g.ctx.R+`","c":"`+g.ctx.C+`","e":`+string(ev.JSON())+`}`)
}

func (g *ghost) commit(to ...*gNode) {
	h := dice.Commit(g.ctx, g.opener, g.roll, g.sides, dice.ID(g.n.node), g.secret)
	for _, n := range to {
		g.send(n, dice.Event{Ph: dice.PhaseCommit, O: g.opener, I: g.roll, H: h})
	}
}

func (g *ghost) reveal(to ...*gNode) {
	for _, n := range to {
		g.send(n, dice.Event{Ph: dice.PhaseReveal, O: g.opener, I: g.roll, S: g.secret, M: [32]byte{1}})
	}
}

// openedRoll returns the roll alice opened, from her own screen events.
func openedRoll(t *testing.T, l *evLog) (r dice.RollID) {
	t.Helper()
	for _, ev := range l.of("calldice") {
		if ev.Dice != nil && ev.Dice.Phase == "open" {
			if len(ev.Dice.Roll) != 32 {
				t.Fatalf("roll id %q", ev.Dice.Roll)
			}
			for i := 0; i < 16; i++ {
				var b byte
				for _, c := range ev.Dice.Roll[2*i : 2*i+2] {
					b <<= 4
					if c >= 'a' {
						b |= byte(c-'a') + 10
					} else {
						b |= byte(c - '0')
					}
				}
				r[i] = b
			}
			return r
		}
	}
	t.Fatal("no roll was opened")
	return
}

func voidOf(l *evLog) *app.DiceView {
	for _, ev := range l.of("calldice") {
		if ev.Dice != nil && ev.Dice.Phase == "void" {
			d := *ev.Dice
			return &d
		}
	}
	return nil
}

// A new account that came by a link commits at some nodes only and then shows its secret: a stray. Where the node
// knows that the account is new, the stray is ignored and the roll stands; where it does not, the stray voids the
// roll. This is the test that the node itself says who is new.
func TestAFreshAccountCannotCancelARollWithAStray(t *testing.T) {
	for _, tc := range []struct {
		name  string
		wait  time.Duration // between dave's joining and the roll
		stand bool          // the roll stands
	}{
		{"dave joined a minute ago", time.Minute, true},
		{"dave joined an hour ago", time.Hour, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, ns, id := laterJoin(t, 11*time.Minute)
			for _, n := range ns {
				n.app.NoDiceTimers()
			}
			alice, bob, carol, dave := ns[0], ns[1], ns[2], ns[3]
			dave.app.SetDiceParticipation(false)
			w.clk.off.Add(int64(tc.wait))
			c := roomWithCall(t, w, ns, id)
			logs := map[string]*evLog{}
			for name, n := range map[string]*gNode{"alice": alice, "bob": bob, "carol": carol} {
				l, stop := callEvents(n)
				defer stop()
				logs[name] = l
			}
			if err := alice.app.RollDice(context.Background(), id, "room", c.CallID, 6); err != nil {
				t.Fatal(err)
			}
			w.drain()
			g := &ghost{t: t, w: w, n: dave, ctx: dice.Ctx{G: id, R: "room", C: c.CallID}, opener: dice.ID(alice.node),
				roll: openedRoll(t, logs["alice"]), sides: 6, secret: [32]byte{7, 7, 7}}
			g.commit(bob, carol) // alice never gets it: two views of who is in
			tickAll(w, ns, id, 6*time.Second)
			tickAll(w, ns, id, time.Second)
			g.reveal(alice, bob, carol)
			w.drain()
			tickAll(w, ns, id, 4*time.Second)
			tickAll(w, ns, id, 8*time.Second)
			for _, name := range []string{"bob", "carol"} {
				rs, v := diceResults(logs[name]), voidOf(logs[name])
				if tc.stand {
					if v != nil || len(rs) != 1 || !rs[0].Verified || len(rs[0].Parts) != 3 {
						t.Errorf("%s: the stray of a fresh account touched the roll: void=%+v results=%+v", name, v, rs)
					}
				} else if v == nil {
					t.Errorf("%s: the stray of an old account did not void the roll: results=%+v", name, rs)
				}
			}
		})
	}
}

// An account commits everywhere and never shows its secret. A node that was fine flags it; a node that was itself in
// trouble in the roll names nobody.
func TestANodeInTroubleNamesNobodyForAMissingReveal(t *testing.T) {
	w, ns, id := laterJoin(t, time.Hour)
	for _, n := range ns {
		n.app.NoDiceTimers()
	}
	alice, bob, carol, dave := ns[0], ns[1], ns[2], ns[3]
	dave.app.SetDiceParticipation(false)
	w.clk.off.Add(int64(time.Hour))
	c := roomWithCall(t, w, ns, id)
	logs := map[string]*evLog{}
	for name, n := range map[string]*gNode{"alice": alice, "bob": bob, "carol": carol} {
		l, stop := callEvents(n)
		defer stop()
		logs[name] = l
	}
	if err := alice.app.RollDice(context.Background(), id, "room", c.CallID, 6); err != nil {
		t.Fatal(err)
	}
	w.drain()
	g := &ghost{t: t, w: w, n: dave, ctx: dice.Ctx{G: id, R: "room", C: c.CallID}, opener: dice.ID(alice.node),
		roll: openedRoll(t, logs["alice"]), sides: 6, secret: [32]byte{5, 5, 5}}
	g.commit(alice, bob, carol)
	w.drain()
	carol.app.SampleTrouble(true, "", 0) // carol's node slept in the roll
	tickAll(w, ns, id, 6*time.Second)
	tickAll(w, ns, id, time.Second)
	tickAll(w, ns, id, 11*time.Second)
	tickAll(w, ns, id, 4*time.Second)
	daveHex := dave.nodeHex()
	for _, name := range []string{"alice", "bob"} {
		v := voidOf(logs[name])
		if v == nil || v.Reason != "noreveal" || len(v.AtFault) != 1 || v.AtFault[0] != daveHex {
			t.Errorf("%s: the missing reveal of dave was not named: %+v", name, v)
		}
	}
	if v := voidOf(logs["carol"]); v != nil && len(v.AtFault) > 0 {
		t.Errorf("carol, whose node was in trouble, named %v", v.AtFault)
	}
}

// A modified opener that frees its slot over and over (a switch the moderator flips, a void) still draws one open in
// ten seconds on the receiver.
func TestAReceiverTakesOneOpenInTenSecondsOfASenderWhateverFreesItsSlot(t *testing.T) {
	w, ns, id, c := diceNodes(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	evB, stop := callEvents(bob)
	defer stop()
	open := func(i int) {
		sendCallWire(t, w, carol, bob, diceWire(id, c.CallID, `{"ph":"open","i":"`+rollID(i)+`","n":6}`))
		w.drain()
	}
	open(1)
	if err := alice.app.SetRoomSwitch(context.Background(), id, "room", "dice", false); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if err := alice.app.SetRoomSwitch(context.Background(), id, "room", "dice", true); err != nil {
		t.Fatal(err)
	}
	w.drain()
	w.clk.off.Add(int64(3 * time.Second))
	open(2) // the slot is free, ten seconds have not passed
	opens := func() (n int) {
		for _, ev := range evB.of("calldice") {
			if ev.Dice != nil && ev.Dice.Phase == "open" {
				n++
			}
		}
		return
	}
	if opens() != 1 {
		t.Fatalf("%d opens of one sender within ten seconds, want 1", opens())
	}
	w.clk.off.Add(int64(8 * time.Second))
	open(3)
	if opens() != 2 {
		t.Fatalf("%d opens after ten seconds, want 2", opens())
	}
}
