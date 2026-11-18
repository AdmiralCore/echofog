package app_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// MSG-STAGE-1, part 1 (docs/protocol/v2/stage.md): a listener cannot be heard, not even by a modified client. The receiver is the
// judge. These tests drive real nodes through the fake chat/2 of the group world, and forged messages through sendCallWire.

// ---- the rig ------------------------------------------------------------------------------------------------------------------

func devOf(n *gNode) [32]byte { return [32]byte(types.PeerPubKeyToID(types.PeerPublicKey(n.pub))) }

func devB64(n *gNode) string { d := devOf(n); return base64.RawURLEncoding.EncodeToString(d[:]) }

// stageSigner announces a signing key per node: the issuer names only peers that announced one.
type stageSigner struct{ n *gNode }

func (s stageSigner) SignAnnounce(string) string {
	h := sha256.Sum256(append([]byte("stage-test-sk"), s.n.node[:]...))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

// fakeGate records what the app asks of the call layer.
type fakeGate struct {
	mu   sync.Mutex
	away bool // the node is not in the call yet: the call layer cannot take the stage
	held bool // the judge was installed for the hold of a late entry

	on    bool
	muted bool
	judge func([32]byte) bool
	offs  int
}

func (g *fakeGate) StageOn(_ string, j func([32]byte) bool) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.away {
		return false
	}
	g.on, g.judge = true, j
	return true
}
func (g *fakeGate) StageOff(string) {
	g.mu.Lock()
	g.on, g.muted, g.judge = false, false, nil
	g.offs++
	g.mu.Unlock()
}
func (g *fakeGate) StageMute(_ string, m bool) { g.mu.Lock(); g.muted = m; g.mu.Unlock() }
func (g *fakeGate) state() (on, muted bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.on, g.muted
}

type stageRig struct {
	w                 *gWorld
	ns                []*gNode
	alice, bob, carol *gNode
	id                string
	call              app.GroupCallInfo
	gates             map[*gNode]*fakeGate
}

// teamNoCoalesce is team with the issuer's window and the repeats of a removal off: the tests drive the fake network by hand.
func teamNoCoalesce(t *testing.T, n int) (*gWorld, []*gNode, string) {
	t.Helper()
	groupWorldConfig = func(c *app.Config) { c.StageCoalesce = -1 }
	defer func() { groupWorldConfig = nil }()
	return team(t, n)
}

// newStageRig: alice (owner, starter) and two members in one voice room call; every node signs and has a gate.
func newStageRig(t *testing.T, n int) *stageRig {
	t.Helper()
	w, ns, id := teamNoCoalesce(t, n)
	r := &stageRig{w: w, ns: ns, id: id, gates: map[*gNode]*fakeGate{}}
	for _, nd := range ns {
		nd.app.SetSignAnnouncer(stageSigner{nd})
		g := &fakeGate{}
		r.gates[nd] = g
		nd.app.SetStageGate(g)
	}
	r.call = roomWithCall(t, w, ns, id)
	r.alice, r.bob = ns[0], ns[1]
	if n > 2 {
		r.carol = ns[2]
	}
	return r
}

func (r *stageRig) info(n *gNode) app.StageView {
	v, _ := n.app.StageInfo(r.id, "room")
	return v
}

func (r *stageRig) wire(kind, e string) string {
	return `{"v":1,"k":"` + kind + `","g":"` + r.id + `","r":"room","c":"` + r.call.CallID + `","e":` + e + `}`
}

func (r *stageRig) stageE(n int, m int, sp ...string) string {
	q := make([]string, len(sp))
	for i, s := range sp {
		q[i] = `"` + s + `"`
	}
	return fmt.Sprintf(`{"n":%d,"m":%d,"sp":[%s]}`, n, m, strings.Join(q, ","))
}

// lettersTo counts the letters the world has delivered to a node so far.
func (r *stageRig) lettersTo(n *gNode) int { return r.w.toNode[n.node] }

func (r *stageRig) allows(at *gNode, who *gNode) bool {
	return at.app.StageAllows(r.call.CallID, devOf(who))
}

// startStage: alice switches the stage on and everybody has it.
func (r *stageRig) startStage(t *testing.T) {
	t.Helper()
	if err := r.alice.app.StageSetMode(context.Background(), r.id, "room", r.call.CallID, true); err != nil {
		t.Fatalf("the starter could not switch the stage on: %v", err)
	}
	r.w.drain()
}

// ---- the happy road -------------------------------------------------------------------------------------------------------------

func TestTheStarterSwitchesOnTheStageGivesAndTakesTheWord(t *testing.T) {
	r := newStageRig(t, 3)
	ctx := context.Background()
	r.startStage(t)
	for _, n := range r.ns {
		v := r.info(n)
		if v.Mode != "stage" || v.Epoch != 1 || len(v.Speakers) != 0 {
			t.Fatalf("a node has %+v after the start", v)
		}
	}
	if on, muted := r.gates[r.bob].state(); !on || !muted {
		t.Fatalf("a listener's gate: on %v muted %v; the core of a listener must be closed", on, muted)
	}
	if on, muted := r.gates[r.alice].state(); !on || muted {
		t.Fatalf("the starter's gate: on %v muted %v; a host speaks", on, muted)
	}
	// the host is heard everywhere; a listener nowhere
	for _, at := range r.ns {
		if at != r.alice && !r.allows(at, r.alice) {
			t.Fatal("the host is not heard")
		}
		if at != r.bob && r.allows(at, r.bob) {
			t.Fatal("a listener is heard in a stage")
		}
	}
	if err := r.alice.app.StageGive(ctx, r.id, "room", r.call.CallID, devB64(r.bob)); err != nil {
		t.Fatalf("give: %v", err)
	}
	r.w.drain()
	if v := r.info(r.carol); v.Epoch != 2 || len(v.Speakers) != 1 || v.Speakers[0] != devB64(r.bob) {
		t.Fatalf("carol has %+v after a give", v)
	}
	if !r.allows(r.carol, r.bob) || r.allows(r.bob, r.carol) {
		t.Fatal("bob is not heard after the word, or carol is")
	}
	if _, muted := r.gates[r.bob].state(); muted {
		t.Fatal("a speaker's core is still closed")
	}
	if err := r.alice.app.StageTake(ctx, r.id, "room", r.call.CallID, devB64(r.bob)); err != nil {
		t.Fatalf("take: %v", err)
	}
	r.w.drain()
	if v := r.info(r.carol); len(v.Speakers) != 0 || r.allows(r.carol, r.bob) {
		t.Fatalf("bob keeps the word after a take: %+v", v)
	}
	if _, muted := r.gates[r.bob].state(); !muted {
		t.Fatal("the core of a speaker whose word was taken did not close at once")
	}
	// the host ends the stage: everybody is heard again, and the gates are open
	if err := r.alice.app.StageSetMode(ctx, r.id, "room", r.call.CallID, false); err != nil {
		t.Fatal(err)
	}
	r.w.drain()
	if !r.allows(r.carol, r.bob) {
		t.Fatal("the stage was closed and a member is still not heard")
	}
}

// R13, R38: a hand goes to the hosts only, and the other members do not even receive it
func TestAHandGoesToTheHostsOnly(t *testing.T) {
	r := newStageRig(t, 3)
	r.startStage(t)
	before := r.lettersTo(r.carol)
	if err := r.bob.app.StageHand(context.Background(), r.id, "room", r.call.CallID, true); err != nil {
		t.Fatalf("hand: %v", err)
	}
	r.w.drain()
	if got := r.lettersTo(r.carol); got != before {
		t.Fatalf("a hand reached another listener (%d letters)", got-before)
	}
	if h := r.info(r.alice).Hands; len(h) != 1 || h[0] != r.bob.nodeHex() {
		t.Fatalf("the starter's hands: %v", h)
	}
	if h := r.info(r.carol).Hands; len(h) != 0 {
		t.Fatalf("a listener sees hands: %v", h)
	}
	// a modified listener that sends its hand to another listener: dropped, no state, no screen event
	ev, stop := callEvents(r.carol)
	defer stop()
	sendCallWire(t, r.w, r.bob, r.carol, r.wire("hand", `{"u":1}`))
	r.w.drain()
	if len(ev.of("callhand")) != 0 || len(r.info(r.carol).Hands) != 0 {
		t.Fatal("a listener kept a hand it was never meant to get (R13)")
	}
	// a hand is lowered (the rate is one in five seconds)
	r.w.clk.off.Add(int64(6 * time.Second))
	_ = r.bob.app.StageHand(context.Background(), r.id, "room", r.call.CallID, false)
	r.w.drain()
	if h := r.info(r.alice).Hands; len(h) != 0 {
		t.Fatalf("a lowered hand is still up: %v", h)
	}
}

// R11: a hand sent ten times the rate draws one
func TestHandsAtTenTimesTheRateDrawOne(t *testing.T) {
	r := newStageRig(t, 3)
	r.startStage(t)
	ev, stop := callEvents(r.alice)
	defer stop()
	for i := 0; i < 10; i++ {
		sendCallWire(t, r.w, r.bob, r.alice, r.wire("hand", `{"u":1}`))
	}
	r.w.drain()
	if got := len(ev.of("callhand")); got != 1 {
		t.Fatalf("ten hands in an instant drew %d screen events, want 1", got)
	}
}

// ---- forged clients ---------------------------------------------------------------------------------------------------------------

// R5, R6, R23: a member that is not a host cannot start a stage, give or take, whatever it claims to be
func TestANonHostCannotStartGiveOrTake(t *testing.T) {
	r := newStageRig(t, 3)
	for _, kind := range []string{"stage", "give", "take"} {
		e := r.stageE(1, 1, devB64(r.bob))
		if kind != "stage" {
			e = fmt.Sprintf(`{"p":"%s","n":0}`, devB64(r.bob))
		}
		sendCallWire(t, r.w, r.bob, r.carol, r.wire(kind, e))
		sendCallWire(t, r.w, r.bob, r.alice, r.wire(kind, e))
	}
	r.w.drain()
	for _, n := range []*gNode{r.alice, r.carol} {
		if v := r.info(n); v.Mode == "stage" || len(v.Speakers) != 0 {
			t.Fatalf("a plain member changed the stage: %+v", v)
		}
	}
	// and a member who calls itself the coordinator in an alive does not become a host by it (R23)
	sendCallWire(t, r.w, r.bob, r.carol, `{"v":1,"k":"alive","g":"`+r.id+`","r":"room","c":"`+r.call.CallID+`","o":"`+peerOf(r.alice)+`","d":"`+hex.EncodeToString(func() []byte { d := devOf(r.bob); return d[:] }())+`","sm":1}`)
	r.w.drain()
	if r.info(r.carol).Mode == "stage" {
		t.Fatal("an sm=1 from a member that is not a host put a node in stage (S-9a, R39)")
	}
}

// R7: the rights are read at every use: a moderator who lost the right loses the stage
func TestAModeratorWhoLosesTheRightLosesTheStage(t *testing.T) {
	r := newStageRig(t, 3)
	ctx := context.Background()
	if err := r.alice.app.GroupSetRole(ctx, r.id, r.bob.nodeHex(), "admin"); err != nil {
		t.Fatal(err)
	}
	r.w.drain()
	sendCallWire(t, r.w, r.bob, r.carol, r.wire("stage", r.stageE(1, 1)))
	r.w.drain()
	if r.info(r.carol).Mode != "stage" {
		t.Fatal("a moderator could not start a stage (the starter's node is in the call but a moderator may when it asks)")
	}
	if err := r.alice.app.GroupSetRole(ctx, r.id, r.bob.nodeHex(), "member"); err != nil {
		t.Fatal(err)
	}
	r.w.drain()
	sendCallWire(t, r.w, r.bob, r.carol, r.wire("stage", r.stageE(2, 1, devB64(r.bob))))
	r.w.drain()
	if v := r.info(r.carol); v.Epoch != 1 || len(v.Speakers) != 0 {
		t.Fatalf("a member who is no longer a moderator moved the stage (R7): %+v", v)
	}
}

// R8, R9, R10, R14: replays, junk rosters, and a frozen epoch
func TestRostersAreJudgedByTheReceiver(t *testing.T) {
	r := newStageRig(t, 3)
	ctx := context.Background()
	_ = ctx
	from := func(n int, m int, sp ...string) {
		sendCallWire(t, r.w, r.alice, r.carol, r.wire("stage", r.stageE(n, m, sp...)))
		r.w.drain()
		r.w.clk.off.Add(int64(3 * time.Second))
	}
	from(3, 1, devB64(r.bob))
	if v := r.info(r.carol); v.Epoch != 3 || len(v.Speakers) != 1 {
		t.Fatalf("first roster: %+v", v)
	}
	from(2, 1) // an older one (R8)
	from(3, 0) // the same epoch again (R9)
	if v := r.info(r.carol); v.Epoch != 3 || v.Mode != "stage" || len(v.Speakers) != 1 {
		t.Fatalf("an old or repeated roster was applied: %+v", v)
	}
	// R10: duplicates, too many, a peer that is not 43 characters, extra members
	long := make([]string, 17)
	for i := range long {
		long[i] = base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%032d", i)))
	}
	from(4, 1, devB64(r.bob), devB64(r.bob))
	from(5, 1, long...)
	from(6, 1, "short")
	sendCallWire(t, r.w, r.alice, r.carol, r.wire("stage", `{"n":7,"m":1,"sp":[],"x":1}`))
	sendCallWire(t, r.w, r.alice, r.carol, r.wire("stage", `{"n":7,"m":1,"sp":["`+strings.Repeat("A", 900)+`"]}`))
	r.w.drain()
	if v := r.info(r.carol); v.Epoch != 3 {
		t.Fatalf("a junk roster was applied: %+v", v)
	}
	// the starter steps by any amount; a moderator may not
	from(900000, 1, devB64(r.bob))
	if v := r.info(r.carol); v.Epoch != 900000 {
		t.Fatalf("the starter could not step over: %+v", v)
	}
}

// R25: the starter leaves and comes back
// R17: the host left: the stage stands and does not open by itself
func TestTheStageStandsWhenTheHostLeaves(t *testing.T) {
	r := newStageRig(t, 3)
	r.startStage(t)
	sendCallWire(t, r.w, r.alice, r.carol, `{"v":1,"k":"leave","g":"`+r.id+`","r":"room","c":"`+r.call.CallID+`"}`)
	r.w.drain()
	r.w.clk.off.Add(int64(100 * time.Second))
	if r.allows(r.carol, r.bob) {
		t.Fatal("a listener's microphone opened because the host left (R17)")
	}
	if r.info(r.carol).Mode != "stage" {
		t.Fatal("the stage fell back to open by itself")
	}
}

// R19, R20, R39: a node that comes late knows the mode from a host's sm, and only from a host
func TestLateEntryClosesOnAHostsSmAndNotOnAnyonesElse(t *testing.T) {
	r := newStageRig(t, 3)
	// carol knows the call but nothing of the stage
	hostDev := func(n *gNode) string { d := devOf(n); return hex.EncodeToString(d[:]) }
	alive := func(from *gNode, sm int) string {
		return `{"v":1,"k":"alive","g":"` + r.id + `","r":"room","c":"` + r.call.CallID + `","o":"` + peerOf(r.alice) + `","d":"` + hostDev(from) + `","f":"` + r.alice.nodeHex() + `","sm":` + fmt.Sprint(sm) + `}`
	}
	sendCallWire(t, r.w, r.bob, r.carol, alive(r.bob, 1)) // not a host
	r.w.drain()
	if r.info(r.carol).Mode == "stage" {
		t.Fatal("an sm from a plain member put the node in stage")
	}
	sendCallWire(t, r.w, r.alice, r.carol, alive(r.alice, 1)) // the host
	r.w.drain()
	if v := r.info(r.carol); v.Mode != "stage" || !v.Waiting {
		t.Fatalf("an sm=1 of a host did not close the node until it holds a roster: %+v", v)
	}
	r.w.clk.off.Add(int64(100 * time.Second))
	if r.allows(r.carol, r.bob) {
		t.Fatal("the node opened after the hold although the call is known to be in stage (R20)")
	}
	if !r.allows(r.carol, r.alice) {
		t.Fatal("the host is not heard while the node waits for the roster")
	}
}

// R24: the events of a stage never reach the log of anybody
func TestTheStageLeavesNoTraceInTheConversationLog(t *testing.T) {
	r := newStageRig(t, 3)
	count := func(n *gNode) map[string]int {
		out := map[string]int{"group": len(n.eng.Log().Export(convlog.Group(r.id), 1<<30))}
		for _, o := range r.ns {
			if o != n {
				out["dm:"+o.nodeHex()[:8]] = len(n.eng.Log().Export(n.eng.DM(o.pub), 1<<30))
			}
		}
		return out
	}
	before := map[*gNode]map[string]int{}
	for _, n := range r.ns {
		before[n] = count(n)
	}
	ctx := context.Background()
	r.startStage(t)
	_ = r.bob.app.StageHand(ctx, r.id, "room", r.call.CallID, true)
	_ = r.alice.app.StageGive(ctx, r.id, "room", r.call.CallID, devB64(r.bob))
	_ = r.alice.app.StageTake(ctx, r.id, "room", r.call.CallID, devB64(r.bob))
	r.w.drain()
	for _, n := range r.ns {
		after := count(n)
		for k, v := range before[n] {
			if after[k] != v {
				t.Fatalf("the stage changed the log %s of %s: %d -> %d", k, n.nodeHex()[:8], v, after[k])
			}
		}
	}
}

// R26, R32: the room's switch off puts the call back to open on its own, and a stage that closes is never stopped by it
func TestTurningTheSwitchOffClosesTheStageAndTheClosingMessageIsExempt(t *testing.T) {
	r := newStageRig(t, 3)
	ctx := context.Background()
	r.startStage(t)
	if err := r.alice.app.SetRoomSwitch(ctx, r.id, "room", "stage", false); err != nil {
		t.Fatal(err)
	}
	r.w.drain()
	for _, n := range []*gNode{r.bob, r.carol} {
		if v := r.info(n); v.Mode == "stage" {
			t.Fatalf("a node stayed in stage after the switch went off (R26): %+v", v)
		}
	}
	if !r.allows(r.carol, r.bob) {
		t.Fatal("the room is not open after the switch went off")
	}
	if on, _ := r.gates[r.bob].state(); on {
		t.Fatal("the call layer was not told that the stage is over")
	}
	// a stage with m=1 is dropped while the switch is off; one with m=0 passes (R32)
	sendCallWire(t, r.w, r.alice, r.carol, r.wire("stage", r.stageE(5, 1)))
	r.w.drain()
	if r.info(r.carol).Mode == "stage" {
		t.Fatal("a stage m=1 was applied while the switch is off")
	}
	if err := r.alice.app.SetRoomSwitch(ctx, r.id, "room", "stage", true); err != nil {
		t.Fatal(err)
	}
	r.startStage(t)
	_ = r.alice.app.SetRoomSwitch(ctx, r.id, "room", "stage", false)
	r.w.drain()
	sendCallWire(t, r.w, r.alice, r.carol, r.wire("stage", r.stageE(900, 0)))
	r.w.drain()
	if r.info(r.carol).Mode == "stage" {
		t.Fatal("the closing stage was stopped by the switch it was closing")
	}
}

// R45, R16: a member that cannot sign or has no sv neither blocks the start nor can close it; the host's screen names it
func TestAMemberWithoutSvDoesNotBlockTheStartAndIsNamed(t *testing.T) {
	w, ns, id := teamNoCoalesce(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	alice.app.SetSignAnnouncer(stageSigner{alice})
	bob.app.SetSignAnnouncer(stageSigner{bob})
	// carol is an older node: no signing key announced, no sv
	g := map[*gNode]*fakeGate{alice: {}, bob: {}, carol: {}}
	for n, gt := range g {
		n.app.SetStageGate(gt)
	}
	c := roomWithCall(t, w, ns, id)
	if err := alice.app.StageSetMode(context.Background(), id, "room", c.CallID, true); err != nil {
		t.Fatalf("one old member blocked the start (N-3): %v", err)
	}
	w.drain()
	v, _ := alice.app.StageInfo(id, "room")
	if v.Mode != "stage" || len(v.Without) != 1 || v.Without[0] != carol.nodeHex() {
		t.Fatalf("the host's screen: %+v, want carol named", v)
	}
	// and she cannot close it: her message is the message of a plain member
	sendCallWire(t, w, carol, bob, `{"v":1,"k":"stage","g":"`+id+`","r":"room","c":"`+c.CallID+`","e":{"n":9,"m":0,"sp":[]}}`)
	w.drain()
	if v, _ := bob.app.StageInfo(id, "room"); v.Mode != "stage" {
		t.Fatal("a member without sv closed the stage (S-1)")
	}
	if bob.app.StageAllows(c.CallID, devOf(carol)) {
		t.Fatal("a member without a signing key has a voice in a stage")
	}
}

// R47 (U1): an alive that claims a starter is not a starter; a listener that makes itself the starter of a node that missed the
// start is not a host there
func TestAClaimedStarterIsNotAHost(t *testing.T) {
	r := newStageRig(t, 3)
	// dave is a fresh node: forget what carol knows of the call, and let bob "announce" first with himself as the starter
	r.carol.app.ForgetGroupCalls()
	bobDev := devOf(r.bob)
	sendCallWire(t, r.w, r.bob, r.carol, `{"v":1,"k":"alive","g":"`+r.id+`","r":"room","c":"`+r.call.CallID+`","o":"`+peerOf(r.alice)+`","d":"`+hex.EncodeToString(bobDev[:])+`","f":"`+r.bob.nodeHex()+`"}`)
	r.w.drain()
	// then bob, who is only a listener, tries what a host may do
	sendCallWire(t, r.w, r.bob, r.carol, r.wire("stage", r.stageE(1, 1, devB64(r.bob))))
	sendCallWire(t, r.w, r.bob, r.carol, `{"v":1,"k":"alive","g":"`+r.id+`","r":"room","c":"`+r.call.CallID+`","o":"`+peerOf(r.alice)+`","f":"`+r.bob.nodeHex()+`","sm":1}`)
	r.w.drain()
	if v := r.info(r.carol); v.Mode == "stage" || len(v.Speakers) != 0 {
		t.Fatalf("a claimed starter acted as a host (R47): %+v", v)
	}
	if r.carol.app.StageAllows(r.call.CallID, bobDev) != true {
		t.Fatal("open call: everybody is heard")
	}
	// the real starter, once heard, is a host
	sendCallWire(t, r.w, r.alice, r.carol, `{"v":1,"k":"call","g":"`+r.id+`","r":"room","c":"`+r.call.CallID+`","o":"`+peerOf(r.alice)+`","f":"`+r.alice.nodeHex()+`"}`)
	sendCallWire(t, r.w, r.alice, r.carol, r.wire("stage", r.stageE(1, 1)))
	r.w.drain()
	if v := r.info(r.carol); v.Mode != "stage" {
		t.Fatalf("the confirmed starter could not start the stage: %+v", v)
	}
}

// R48 (U2): the judge lets the devices of a host account through and leaves who sealed the unit to the signature: a second device
// holds another key than the one the account announced, its entry is Wrong and its units are dropped (media: TestStageSecondDevice...).
// A roster must not name a host's device (it speaks by account), and a host's device is never given the word again.
func TestADeviceOfAHostIsJudgedByAccountAndARosterCannotNameIt(t *testing.T) {
	r := newStageRig(t, 3)
	second := [32]byte{0xD2, 1, 2, 3}
	first := devOf(r.alice)
	r.carol.app.SetDeviceResolver(func(d [32]byte) ([32]byte, bool) {
		if d == second || d == first {
			return r.alice.node, true
		}
		for _, n := range r.ns {
			if devOf(n) == d {
				return n.node, true
			}
		}
		return [32]byte{}, false
	})
	r.startStage(t)
	if !r.carol.app.StageAllows(r.call.CallID, first) || !r.carol.app.StageAllows(r.call.CallID, second) {
		t.Fatal("a device of the host's account is not let through to the signature check")
	}
	sendCallWire(t, r.w, r.alice, r.carol, r.wire("stage", r.stageE(5, 1, base64.RawURLEncoding.EncodeToString(second[:]))))
	r.w.drain()
	if v := r.info(r.carol); v.Epoch != 1 {
		t.Fatalf("a roster that names a host's device was applied: %+v", v)
	}
}

// R52 (M5): three changes inside ten seconds, each with the repeats of a removal, are all applied
func TestThreeChangesInTenSecondsAreAllApplied(t *testing.T) {
	r := newStageRig(t, 3)
	ctx := context.Background()
	r.startStage(t)
	_ = ctx
	n := 2
	step := func(m int, sp ...string) {
		for i := 0; i < 3; i++ { // the repeats of a roster that removes
			sendCallWire(t, r.w, r.alice, r.carol, r.wire("stage", r.stageE(n, m, sp...)))
		}
		r.w.drain()
		n++
		r.w.clk.off.Add(int64(2 * time.Second))
	}
	step(1, devB64(r.bob))
	step(1)
	step(1, devB64(r.bob))
	if v := r.info(r.carol); v.Epoch != 4 || len(v.Speakers) != 1 {
		t.Fatalf("carol holds %+v, want epoch 4 with a speaker (M5)", v)
	}
}

// R53 (M4): a node that entered late and has heard none of the speakers applies a full roster and plays them by the keys it holds
func TestALateNodeAppliesAFullRosterItHasNotHeardTheSpeakersOf(t *testing.T) {
	r := newStageRig(t, 3)
	var sp []string
	var devs [][32]byte
	for i := 0; i < 16; i++ {
		d := [32]byte{0x77, byte(i)}
		devs = append(devs, d)
		sp = append(sp, base64.RawURLEncoding.EncodeToString(d[:]))
	}
	sendCallWire(t, r.w, r.alice, r.carol, r.wire("stage", r.stageE(1, 1, sp...)))
	r.w.drain()
	v := r.info(r.carol)
	if v.Mode != "stage" || len(v.Speakers) != 16 {
		t.Fatalf("a roster of 16 speakers that the node never heard of was refused: %+v (M4)", v)
	}
	for _, d := range devs {
		if !r.carol.app.StageAllows(r.call.CallID, d) {
			t.Fatal("a named speaker is not heard by the node that came late")
		}
	}
	if r.allows(r.carol, r.bob) {
		t.Fatal("a listener is heard")
	}
}

// R55 (M8): the worst alive fits in 1024 bytes
func TestTheWorstAliveFitsInAKilobyte(t *testing.T) {
	if n := app.WorstAliveLen(); n == 0 || n > 1024 {
		t.Fatalf("the worst alive is %d bytes, the limit is 1024", n)
	}
}

// S-4, R21: a listener's core does not whisper
func TestAListenerMayNotPressAWhisper(t *testing.T) {
	r := newStageRig(t, 3)
	r.startStage(t)
	if err := r.bob.app.WhisperMayPress(r.call.CallID); err == nil {
		t.Fatal("a listener may press a whisper in a stage")
	}
	if err := r.alice.app.WhisperMayPress(r.call.CallID); err != nil && err != app.ErrWhisperOff {
		t.Fatalf("the host may not press: %v", err)
	}
}

// R21: the target of a whisper drops a listener's whisper in a stage, in silence; a speaker and a host may whisper
func TestTheTargetOfAWhisperDropsAListenersInAStage(t *testing.T) {
	r := newStageRig(t, 3)
	long := time.Unix(0, 0)
	if !r.carol.app.WhisperAdmit(r.call.CallID, r.bob.nodeHex(), long) {
		t.Fatal("the control: bob's whisper is admitted before the stage")
	}
	r.startStage(t)
	if r.carol.app.WhisperAdmit(r.call.CallID, r.bob.nodeHex(), long) {
		t.Fatal("a listener's whisper was admitted in a stage (R21)")
	}
	if !r.carol.app.WhisperAdmit(r.call.CallID, r.alice.nodeHex(), long) {
		t.Fatal("a host's whisper was dropped")
	}
	if err := r.alice.app.StageGive(context.Background(), r.id, "room", r.call.CallID, devB64(r.bob)); err != nil {
		t.Fatal(err)
	}
	r.w.drain()
	if !r.carol.app.WhisperAdmit(r.call.CallID, r.bob.nodeHex(), long) {
		t.Fatal("a speaker's whisper was dropped")
	}
}

// review 1: a node that hears of a stage before it is in the call gets the judge and the gate when it enters (and not never)
func TestANodeThatEntersAfterTheStageBeganGetsTheJudgeAndTheGate(t *testing.T) {
	r := newStageRig(t, 3)
	r.gates[r.carol].setAway(true) // carol's call layer is not in the call yet
	r.startStage(t)
	if on, _ := r.gates[r.carol].state(); on {
		t.Fatal("the control: the call layer took a stage before it was in the call")
	}
	r.gates[r.carol].setAway(false)
	if err := r.carol.app.KeepGroupCallAlive(context.Background(), r.id, "room", r.call.CallID, r.call.Coordinator); err != nil {
		t.Fatal(err)
	}
	if on, muted := r.gates[r.carol].state(); !on || !muted {
		t.Fatalf("a node that entered after the start has gate on=%v muted=%v: it plays everybody and its own microphone is open", on, muted)
	}
}

// review 3: a forged `call` for a call that is going on does not make its sender the starter
func TestAForgedCallDoesNotMakeAMemberTheStarter(t *testing.T) {
	r := newStageRig(t, 3)
	r.carol.app.ForgetGroupCalls()
	bobDev := devOf(r.bob)
	sendCallWire(t, r.w, r.bob, r.carol, `{"v":1,"k":"alive","g":"`+r.id+`","r":"room","c":"`+r.call.CallID+`","o":"`+peerOf(r.alice)+`","d":"`+hex.EncodeToString(bobDev[:])+`","f":"`+r.bob.nodeHex()+`"}`)
	sendCallWire(t, r.w, r.bob, r.carol, `{"v":1,"k":"call","g":"`+r.id+`","r":"room","c":"`+r.call.CallID+`","o":"`+peerOf(r.alice)+`"}`)
	sendCallWire(t, r.w, r.bob, r.carol, r.wire("stage", r.stageE(1, 1, devB64(r.bob))))
	r.w.drain()
	if v := r.info(r.carol); v.Mode == "stage" {
		t.Fatalf("a member made itself the starter with a call for an id that was going on: %+v", v)
	}
}

// review 2, 5: the judge never waits for the app's call book (it runs under the call layer's lock)
func TestTheJudgeDoesNotTakeTheCallBookLock(t *testing.T) {
	r := newStageRig(t, 3)
	r.startStage(t)
	r.gates[r.carol].mu.Lock()
	j := r.gates[r.carol].judge
	r.gates[r.carol].mu.Unlock()
	if j == nil {
		t.Fatal("no judge was handed over")
	}
	release := r.carol.app.HoldCallBook()
	done := make(chan bool, 1)
	go func() { done <- j(devOf(r.bob)) }()
	select {
	case ok := <-done:
		release()
		if ok {
			t.Fatal("a listener is heard")
		}
	case <-time.After(time.Second):
		release()
		t.Fatal("the judge waited for the call book: a lock-order deadlock with the call layer")
	}
}

// review 7: an issuer that is too fast hears of it, instead of a given word that never came
func TestAnIssuerThatIsTooFastIsTold(t *testing.T) {
	r := newStageRig(t, 3)
	r.startStage(t)
	var last error
	for i := 0; i < 8; i++ {
		var err error
		if i%2 == 0 {
			err = r.alice.app.StageGive(context.Background(), r.id, "room", r.call.CallID, devB64(r.bob))
		} else {
			err = r.alice.app.StageTake(context.Background(), r.id, "room", r.call.CallID, devB64(r.bob))
		}
		if err != nil {
			last = err
		}
	}
	if last == nil {
		t.Fatal("eight changes in one instant: the rate of five dropped some in silence")
	}
}

func (g *fakeGate) setAway(v bool) { g.mu.Lock(); g.away = v; g.mu.Unlock() }
