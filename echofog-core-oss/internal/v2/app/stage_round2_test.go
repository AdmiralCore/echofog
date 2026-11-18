package app_test

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// Round 2 of the acceptance (reports/MSG-STAGE-1-accept.md): H1 the hold of a late entry through the call layer, H2 the cost of the
// judge, H3 the missing tests of the plan R1-R55.

func (g *fakeGate) StageHold(_ string, j func([32]byte) bool) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.away {
		return false
	}
	g.judge, g.held = j, true
	return true
}

// H1 (R19, R46): a node that enters a call whose host it has not heard drops the voice of non-hosts for 3 s, in the real call layer
// (the dispatcher's judge), not only in the state; and plays by what it holds after the 3 s.
func TestAJoinerHoldsNonHostsForThreeSecondsInTheCallLayer(t *testing.T) {
	r := newCtlRig(t)
	r.calls.EnableStage(r.bob.app)
	cm := r.calls.Manager()
	// bob has heard no host: he forgets the call and hears it again from an alive that carries no stage member
	r.bob.app.ForgetGroupCalls()
	r.w.clk.off.Add(int64(31 * time.Second)) // the cooldown of a new call announced by the same member
	sendCallWire(t, r.w, r.alice, r.bob, `{"v":1,"k":"alive","g":"`+r.id+`","r":"room","c":"`+r.call.CallID+`","o":"`+peerOf(r.alice)+`","f":"`+r.alice.nodeHex()+`","sk":"`+stageSigner{r.alice}.SignAnnounce("")+`"}`)
	r.w.drain()
	if err := r.bob.app.KeepGroupCallAlive(context.Background(), r.id, "room", r.call.CallID, r.call.Coordinator); err != nil {
		t.Fatal(err)
	}
	if cm.StageAllows(types.PeerID(devCarol)) {
		t.Fatal("a listener speaking at the moment of entry is played by the call layer (R19)")
	}
	if !cm.StageAllows(types.PeerID(devAlice)) {
		t.Fatal("the host is dropped in the hold")
	}
	r.w.clk.off.Add(int64(4 * time.Second))
	if !cm.StageAllows(types.PeerID(devCarol)) {
		t.Fatal("after 3 s with no host heard the node must play by what it holds (the stated boundary)")
	}
}

// H1: a host announcement ends the hold at once
func TestTheFirstHostAnnouncementEndsTheHoldInTheCallLayer(t *testing.T) {
	r := newCtlRig(t)
	r.calls.EnableStage(r.bob.app)
	cm := r.calls.Manager()
	r.bob.app.ForgetGroupCalls()
	r.w.clk.off.Add(int64(31 * time.Second)) // the cooldown of a new call announced by the same member
	sendCallWire(t, r.w, r.alice, r.bob, `{"v":1,"k":"alive","g":"`+r.id+`","r":"room","c":"`+r.call.CallID+`","o":"`+peerOf(r.alice)+`","f":"`+r.alice.nodeHex()+`","sk":"`+stageSigner{r.alice}.SignAnnounce("")+`"}`)
	r.w.drain()
	_ = r.bob.app.KeepGroupCallAlive(context.Background(), r.id, "room", r.call.CallID, r.call.Coordinator)
	if cm.StageAllows(types.PeerID(devCarol)) {
		t.Fatal("the control: the hold is not running")
	}
	sendCallWire(t, r.w, r.alice, r.bob, `{"v":1,"k":"alive","g":"`+r.id+`","r":"room","c":"`+r.call.CallID+`","o":"`+peerOf(r.alice)+`","f":"`+r.alice.nodeHex()+`","sm":0}`)
	r.w.drain()
	if !cm.StageAllows(types.PeerID(devCarol)) {
		t.Fatal("the host said open and the hold went on")
	}
}

// H2: a flood of units of one listener costs a lookup in a map, not a scan of the group's members for each unit
func TestTheJudgeDoesNotScanTheGroupForEveryUnit(t *testing.T) {
	r := newStageRig(t, 3)
	r.startStage(t)
	r.gates[r.carol].mu.Lock()
	j := r.gates[r.carol].judge
	r.gates[r.carol].mu.Unlock()
	j(devOf(r.bob)) // warm
	before := app.StageScans()
	for i := 0; i < 5000; i++ {
		if j(devOf(r.bob)) {
			t.Fatal("a listener is heard")
		}
	}
	if n := app.StageScans() - before; n > 2 {
		t.Fatalf("5000 units of a listener made %d scans of the group's members; the cost of a flood must be a comparison", n)
	}
	// and the answers are the same for a speaker and a host
	_ = r.alice.app.StageGive(context.Background(), r.id, "room", r.call.CallID, devB64(r.bob))
	r.w.drain()
	if !j(devOf(r.bob)) || !j(devOf(r.alice)) || j(devOf(r.carol)) {
		t.Fatal("the cached judge answers differently")
	}
}

// R25: the starter leaves and comes back (§4.2): a moderator issues while it is away, the starter steps over when it returns
func TestTheStarterLeavesAndComesBack(t *testing.T) {
	r := newStageRig(t, 3)
	ctx := context.Background()
	if err := r.alice.app.GroupSetRole(ctx, r.id, r.bob.nodeHex(), "admin"); err != nil {
		t.Fatal(err)
	}
	r.w.drain()
	r.startStage(t)
	sendCallWire(t, r.w, r.alice, r.bob, `{"v":1,"k":"leave","g":"`+r.id+`","r":"room","c":"`+r.call.CallID+`"}`)
	sendCallWire(t, r.w, r.alice, r.carol, `{"v":1,"k":"leave","g":"`+r.id+`","r":"room","c":"`+r.call.CallID+`"}`)
	r.w.drain()
	if err := r.bob.app.StageGive(ctx, r.id, "room", r.call.CallID, devB64(r.carol)); err != nil {
		t.Fatalf("a moderator could not issue while the starter is away: %v", err)
	}
	r.w.drain()
	if v := r.info(r.carol); v.Epoch != 2 || !v.Speaker {
		t.Fatalf("carol did not get the word from the moderator: %+v", v)
	}
	// the starter returns and steps over
	r.w.clk.off.Add(int64(46 * time.Second))
	_ = r.alice.app.KeepGroupCallAlive(ctx, r.id, "room", r.call.CallID, r.call.Coordinator)
	r.w.drain()
	if err := r.alice.app.StageTake(ctx, r.id, "room", r.call.CallID, devB64(r.carol)); err != nil {
		t.Fatalf("the returned starter could not take the word: %v", err)
	}
	r.w.drain()
	if v := r.info(r.carol); v.Speaker || v.Epoch < 3 {
		t.Fatalf("the starter's roster was not applied after it came back: %+v (alice has %+v)", v, r.info(r.alice))
	}
}

// R37: a member whose roster differs at the same epoch (its `sr`) is sent the host's roster
func TestAHostAnswersAMemberWhoseRosterHashDiffers(t *testing.T) {
	r := newStageRig(t, 3)
	r.startStage(t)
	sendCallWire(t, r.w, r.carol, r.alice, `{"v":1,"k":"alive","g":"`+r.id+`","r":"room","c":"`+r.call.CallID+`","o":"`+peerOf(r.alice)+`","f":"`+r.alice.nodeHex()+`","sv":1,"sn":1,"sr":"AAAAAAAAAAA"}`)
	r.w.clk.off.Add(int64(11 * time.Second))
	r.w.drain()
	if got := r.lettersFrom(r.alice, r.carol, "stage"); got == 0 {
		t.Fatal("a host did not answer a member whose roster hash differs (R37)")
	}
}

// R40: the pairing of a device with an account never comes from a field of a payload
func TestADeviceIsNotBoundToAnAccountByAClaimedField(t *testing.T) {
	r := newStageRig(t, 3)
	r.startStage(t)
	carolDev := devOf(r.carol)
	before := r.allows(r.carol, r.bob)
	// bob's alive names carol's device as his own
	sendCallWire(t, r.w, r.bob, r.carol, `{"v":1,"k":"alive","g":"`+r.id+`","r":"room","c":"`+r.call.CallID+`","o":"`+peerOf(r.alice)+`","d":"`+hex.EncodeToString(carolDev[:])+`","f":"`+r.alice.nodeHex()+`","sv":1}`)
	r.w.drain()
	if r.allows(r.carol, r.bob) != before || r.allows(r.alice, r.carol) {
		t.Fatal("a claimed device changed who is heard")
	}
	if err := r.alice.app.StageGive(context.Background(), r.id, "room", r.call.CallID, devB64(r.carol)); err != nil {
		t.Fatal(err)
	}
	r.w.drain()
	if !r.allows(r.bob, r.carol) || r.allows(r.bob, r.alice) == false {
		t.Fatal("the word given to carol was not carol's")
	}
	if r.allows(r.alice, r.bob) {
		t.Fatal("bob took the word by claiming carol's device")
	}
}

// R42: six gives at once make one roster, not six
func TestSixGivesInAnInstantAreOneRoster(t *testing.T) {
	groupWorldConfig = func(c *app.Config) { c.StageCoalesce = 60 * time.Millisecond }
	w, ns, id := team(t, 7)
	groupWorldConfig = nil
	r := &stageRig{w: w, ns: ns, id: id, gates: map[*gNode]*fakeGate{}}
	for _, nd := range ns {
		nd.app.SetSignAnnouncer(stageSigner{nd})
		g := &fakeGate{}
		r.gates[nd] = g
		nd.app.SetStageGate(g)
	}
	r.call = roomWithCall(t, w, ns, id)
	r.alice = ns[0]
	if err := r.alice.app.StageSetMode(context.Background(), id, "room", r.call.CallID, true); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	w.drain()
	for _, n := range ns[1:] {
		if err := r.alice.app.StageGive(context.Background(), id, "room", r.call.CallID, devB64(n)); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(250 * time.Millisecond)
	w.drain()
	v, _ := ns[3].app.StageInfo(id, "room")
	if v.Epoch != 2 || len(v.Speakers) != 6 {
		t.Fatalf("a receiver holds %+v: six gives in an instant must be one roster of epoch 2 with six speakers (R42)", v)
	}
}

// R14, R15: a member without sv that comes in after the start is named, plays nothing and does not hold anyone back
func TestAnOlderNodeThatComesInAfterTheStartIsLeftOutAndNamed(t *testing.T) {
	w, ns, id := teamNoCoalesce(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	for _, n := range []*gNode{alice, bob} {
		n.app.SetSignAnnouncer(stageSigner{n})
		n.app.SetStageGate(&fakeGate{})
	}
	c := roomWithCall(t, w, []*gNode{alice, bob}, id)
	if err := alice.app.StageSetMode(context.Background(), id, "room", c.CallID, true); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if err := carol.app.KeepGroupCallAlive(context.Background(), id, "room", c.CallID, c.Coordinator); err != nil { // an older node comes in
		t.Fatal(err)
	}
	w.drain()
	v, _ := alice.app.StageInfo(id, "room")
	if len(v.Without) != 1 || v.Without[0] != carol.nodeHex() {
		t.Fatalf("the host's screen after an older node came in: %+v", v)
	}
	if v.Mode != "stage" {
		t.Fatal("an older node coming in changed the stage")
	}
	if bob.app.StageAllows(c.CallID, devOf(carol)) {
		t.Fatal("an older node that came in after the start has a voice")
	}
}

// R32: a node that restarted in a room whose switch is off still takes the roster that closes the stage
func TestARestartedNodeTakesTheClosingRosterWithTheSwitchOff(t *testing.T) {
	r := newStageRig(t, 3)
	r.carol.app.ForgetGroupCalls()
	r.w.clk.off.Add(int64(31 * time.Second)) // the cooldown of a new call announced by the same member
	sendCallWire(t, r.w, r.alice, r.carol, `{"v":1,"k":"call","g":"`+r.id+`","r":"room","c":"`+r.call.CallID+`","o":"`+peerOf(r.alice)+`","f":"`+r.alice.nodeHex()+`"}`)
	sendCallWire(t, r.w, r.alice, r.carol, `{"v":1,"k":"rcfg","g":"`+r.id+`","r":"room","c":"`+r.call.CallID+`","s":{"stage":false}}`)
	sendCallWire(t, r.w, r.alice, r.carol, r.wire("stage", r.stageE(1, 0)))
	r.w.drain()
	if v := r.info(r.carol); v.Epoch != 1 || v.Mode != "open" {
		t.Fatalf("the closing roster was not taken by a node with n=0 and the switch off: %+v", v)
	}
}

// R55: the alive a node really builds in a stage fits in a kilobyte and carries the stage members
func TestARealAliveInAStageFitsAndCarriesTheMembers(t *testing.T) {
	r := newStageRig(t, 3)
	r.startStage(t)
	_ = r.alice.app.StageGive(context.Background(), r.id, "room", r.call.CallID, devB64(r.bob))
	r.w.drain()
	r.w.clk.off.Add(int64(46 * time.Second))
	_ = r.alice.app.KeepGroupCallAlive(context.Background(), r.id, "room", r.call.CallID, r.call.Coordinator)
	md := r.lastAliveOf(r.alice)
	if md == "" {
		t.Fatal("no alive was sent")
	}
	if len(md) > 1024 {
		t.Fatalf("a real alive is %d bytes", len(md))
	}
	for _, want := range []string{`"sv":1`, `"sn":2`, `"sr":"`, `"sm":1`} {
		if !strings.Contains(md, want) {
			t.Fatalf("the alive lacks %s: %s", want, md)
		}
	}
}

// lettersFrom counts the letters of a kind that from sent to to (a forged letter is not one: it is put in the queue by the test).
func (r *stageRig) lettersFrom(from, to *gNode, kind string) int {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	n := 0
	for _, l := range r.w.sentLog {
		if l.from == from.node && l.to == to.node && strings.Contains(l.pm.GetMetadata(), `"k":"`+kind+`"`) {
			n++
		}
	}
	return n
}

// lastAliveOf is the last alive a node sent.
func (r *stageRig) lastAliveOf(n *gNode) string {
	r.w.mu.Lock()
	defer r.w.mu.Unlock()
	out := ""
	for _, l := range r.w.sentLog {
		if l.from == n.node && strings.Contains(l.pm.GetMetadata(), `"k":"alive"`) {
			out = l.pm.GetMetadata()
		}
	}
	return out
}

// the call layer knows a call by the room derived from its secret: what the app announces and installs must be found by that id
func TestTheCallLayerIsReachedByTheAppsCallId(t *testing.T) {
	r := newCtlRig(t)
	r.calls.EnableSign(r.bob.app)
	r.calls.EnableStage(r.bob.app)
	if sk := r.bob.app.SignAnnounceForTest(r.call.CallID); len(sk) != 43 {
		t.Fatalf("a node in the call announces no signing key for the call's secret (%q): there is no stage without one", sk)
	}
}

// H2 (round 3): the Broadcaster of a unit is a field of its header that a listener forges, so a flood of random devices must cost a
// comparison too, not a scan of the group's members per unit
func TestAFloodOfRandomBroadcastersDoesNotScanTheGroup(t *testing.T) {
	r := newStageRig(t, 3)
	r.startStage(t)
	r.gates[r.carol].mu.Lock()
	j := r.gates[r.carol].judge
	r.gates[r.carol].mu.Unlock()
	j(devOf(r.bob)) // warm
	before := app.StageScans()
	for i := 0; i < 5000; i++ {
		var d [32]byte
		binary.BigEndian.PutUint64(d[:], uint64(i)+1)
		binary.BigEndian.PutUint64(d[8:], 0x9e3779b97f4a7c15*uint64(i+7))
		if j(d) {
			t.Fatal("a stranger is heard on a stage")
		}
	}
	if n := app.StageScans() - before; n > 2 {
		t.Fatalf("5000 units of random Broadcasters made %d scans of the group's members; the cost of a flood must be a comparison", n)
	}
}

// STAGE-UI-1: the host's screen names the devices of an account with a hand up (and of one without a stage), so that "give the word"
// can name the peer that is in the call
func TestAHostSeesTheDevicesOfAHandAndOfAMemberWithoutTheStage(t *testing.T) {
	r := newStageRig(t, 3)
	r.startStage(t)
	if err := r.bob.app.StageHand(context.Background(), r.id, "room", r.call.CallID, true); err != nil {
		t.Fatalf("hand: %v", err)
	}
	r.w.drain()
	v := r.info(r.alice)
	devs := v.Devices[r.bob.nodeHex()]
	d := devOf(r.bob)
	if len(v.Hands) != 1 || !containsStr(devs, hex.EncodeToString(d[:])) {
		t.Fatalf("hands %v devices %v: the host cannot name bob's device", v.Hands, v.Devices)
	}
	if _, leaked := r.info(r.carol).Devices[r.bob.nodeHex()]; leaked {
		t.Fatal("a listener is told the devices of a member with a hand up")
	}
}

// the layout of speakers and listeners needs the hosts: a host is a speaker without being named in the roster (stage.md §2)
func TestEveryScreenIsToldWhoTheHostsAre(t *testing.T) {
	r := newStageRig(t, 3)
	r.startStage(t)
	v := r.info(r.carol)
	d := devOf(r.alice)
	if !containsStr(v.Hosts, r.alice.nodeHex()) || !containsStr(v.Devices[r.alice.nodeHex()], hex.EncodeToString(d[:])) {
		t.Fatalf("hosts %v devices %v: a listener's screen cannot tell the host's tile", v.Hosts, v.Devices)
	}
	if containsStr(v.Hosts, r.bob.nodeHex()) {
		t.Fatal("a member that is no host is named a host")
	}
}

func containsStr(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
