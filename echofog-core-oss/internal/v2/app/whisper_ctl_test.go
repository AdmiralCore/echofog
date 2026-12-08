package app_test

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/call/callnet"
	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/call/whisper"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// whisperHost is a call host that can do whisper: the fake host with a policy, a link and a map from the
// device of a call member to its account.
type whisperHost struct {
	*fakeCallHost
	nodes map[[32]byte][32]byte
}

func (h *whisperHost) WhisperPolicy() whisper.Policy { return whisper.Policy{Route: route.Auto} }
func (h *whisperHost) WhisperLink(device [32]byte) (route.Link, bool) {
	return callFakeLink{kinds: map[mux.PathKind]int{mux.PathDirect: 1}}, true
}
func (h *whisperHost) DialSession(context.Context, [32]byte) error { return nil }
func (h *whisperHost) NodeOfDevice(d [32]byte) ([32]byte, bool)    { n, ok := h.nodes[d]; return n, ok }

var (
	devAlice = [32]byte{0xA1}
	devCarol = [32]byte{0xC1}
)

// ctlRig: bob is in alice's room call with whisper on; alice is a member whose device bob can map to its account.
type ctlRig struct {
	w      *gWorld
	alice  *gNode
	bob    *gNode
	carol  *gNode
	id     string
	call   app.GroupCallInfo
	calls  *app.Calls
	ctl    *app.WhisperCtl
	host   *whisperHost
	events *evLog
	wk     []byte
	self   [32]byte
}

func newCtlRig(t *testing.T) *ctlRig {
	t.Helper()
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	if _, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{ID: "room", Name: "Комната", Voice: true}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	c, err := alice.app.StartRoomCall(ctx, id, "room")
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	host := &whisperHost{fakeCallHost: newFakeCallHost(), nodes: map[[32]byte][32]byte{devAlice: alice.node, devCarol: carol.node}}
	s := newFakeSigner()
	calls, err := app.NewCalls(app.CallsConfig{Host: host, Signer: s, Self: types.PeerPubKeyToID(s.pub), Now: w.clk.Now})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = calls.Leave() })
	ctl := calls.EnableWhisper(bob.app)
	if ctl == nil {
		t.Fatal("whisper did not enable for a host that can do it")
	}
	if _, err := calls.Join(c.CallID, c.Coordinator, 1000, ""); err != nil {
		t.Fatalf("Join: %v", err)
	}
	ctl.SetLine(true)
	ev, stop := callEvents(bob)
	t.Cleanup(stop)
	_, wk := ctl.WhisperAnnounce(c.CallID)
	raw, err := base64.RawURLEncoding.DecodeString(wk)
	if err != nil || len(raw) != 32 {
		t.Fatalf("announced wk %q: %v", wk, err)
	}
	return &ctlRig{w: w, alice: alice, bob: bob, carol: carol, id: id, call: c, calls: calls, ctl: ctl, host: host, events: ev, wk: raw, self: [32]byte(calls.Self())}
}

// offer makes alice's whisper to bob and delivers its offer through the host's call transport.
func (r *ctlRig) offer(t *testing.T) *whisper.Sender { return r.offerFrom(t, devAlice) }

func (r *ctlRig) offerFrom(t *testing.T, dev [32]byte) *whisper.Sender {
	t.Helper()
	snap, _ := r.calls.Manager().Snapshot()
	s, err := whisper.NewSender(whisper.Params{CallID: r.call.CallID, Whisperer: dev, Target: r.self, TargetWK: r.wk, Epoch: snap.Epoch, Now: r.w.clk.Now()})
	if err != nil {
		t.Fatal(err)
	}
	r.host.CallTransport().Deliver(callnet.Inbound{Device: dev, Type: frame.DgramCallWhisper, Payload: s.Offer(), Path: mux.PathDirect})
	return s
}

func (r *ctlRig) sawStart() bool { return len(r.events.of("callwhisper")) > 0 && r.phase("start") > 0 }
func (r *ctlRig) phase(p string) int {
	n := 0
	for _, e := range r.events.of("callwhisper") {
		if e.Phase == p {
			n++
		}
	}
	return n
}

func (r *ctlRig) pastHeardRule() { r.w.clk.off.Add(int64(51 * time.Second)) }

// vwhisper.md §10 (N5): the late-entry rule has its edge at 50 s.
func TestWhisperAdmitEdgeIsFiftySeconds(t *testing.T) {
	r := newCtlRig(t)
	r.w.clk.off.Add(int64(time.Minute))
	_ = r.carol.app.KeepGroupCallAlive(context.Background(), r.id, "room", r.call.CallID, r.call.Coordinator) // an ordinary member
	r.w.drain()
	r.bob.app.ForgetModeratorHeard(r.call.CallID) // a node that has just come in has heard no moderator
	now := r.w.clk.Now()
	for _, c := range []struct {
		in   time.Duration
		want bool
	}{{0, false}, {49 * time.Second, false}, {50 * time.Second, true}, {time.Hour, true}} {
		if got := r.bob.app.WhisperAdmit(r.call.CallID, r.carol.nodeHex(), now.Add(-c.in)); got != c.want {
			t.Fatalf("in the call for %v: admitted = %v, want %v", c.in, got, c.want)
		}
	}
}

// §6: a member the target blocked may not whisper to it.
func TestWhisperAdmitRefusesABlockedWhisperer(t *testing.T) {
	r := newCtlRig(t)
	old := r.w.clk.Now().Add(-time.Hour)
	if !r.bob.app.WhisperAdmit(r.call.CallID, r.alice.nodeHex(), old) {
		t.Fatal("the control was refused")
	}
	r.bob.befriend(t, r.alice)
	if err := r.bob.app.Block(r.alice.nodeHex()); err != nil {
		t.Fatal(err)
	}
	if r.bob.app.WhisperAdmit(r.call.CallID, r.alice.nodeHex(), old) {
		t.Fatal("a blocked member was admitted")
	}
}

// §6: a member who may not speak in the room (muted by a moderator) may not whisper.
func TestWhisperAdmitRefusesAMutedWhisperer(t *testing.T) {
	r := newCtlRig(t)
	ctx := context.Background()
	r.w.clk.off.Add(int64(time.Minute))
	_ = r.carol.app.KeepGroupCallAlive(ctx, r.id, "room", r.call.CallID, r.call.Coordinator) // carol is in the call
	r.w.drain()
	old := r.w.clk.Now().Add(-time.Hour)
	if !r.bob.app.WhisperAdmit(r.call.CallID, r.carol.nodeHex(), old) {
		t.Fatal("the control was refused")
	}
	if err := r.alice.app.GroupTimeout(ctx, r.id, r.carol.nodeHex(), 10); err != nil {
		t.Fatal(err)
	}
	r.w.drain()
	if r.bob.app.WhisperAdmit(r.call.CallID, r.carol.nodeHex(), old) {
		t.Fatal("a member muted by a moderator was admitted")
	}
}

// §7: a whisper that is going on ends when the room's switch goes off, in a moment and without a new offer.
func TestAGoingWhisperEndsWhenTheRoomTurnsItOff(t *testing.T) {
	r := newCtlRig(t)
	r.pastHeardRule()
	r.offer(t)
	if !r.sawStart() {
		t.Fatal("the whisper did not start (control)")
	}
	sendCallWire(t, r.w, r.alice, r.bob, `{"v":1,"k":"rcfg","g":"`+r.id+`","r":"room","c":"`+r.call.CallID+`","s":{"whisper":false}}`)
	r.w.drain()
	waitEnd(t, r)
}

// §7 (acceptance 11): admission is kept for the whole whisper, not only at the offer: a block ends it.
func TestAGoingWhisperEndsWhenTheWhispererIsBlocked(t *testing.T) {
	r := newCtlRig(t)
	r.pastHeardRule()
	r.offer(t)
	if !r.sawStart() {
		t.Fatal("the whisper did not start (control)")
	}
	r.bob.befriend(t, r.alice)
	if err := r.bob.app.Block(r.alice.nodeHex()); err != nil {
		t.Fatal(err)
	}
	waitEnd(t, r)
}

// and so does a moderator's mute of the whisperer.
func TestAGoingWhisperEndsWhenTheWhispererIsMuted(t *testing.T) {
	r := newCtlRig(t)
	ctx := context.Background()
	r.w.clk.off.Add(int64(time.Minute))
	_ = r.carol.app.KeepGroupCallAlive(ctx, r.id, "room", r.call.CallID, r.call.Coordinator)
	r.w.drain()
	r.pastHeardRule()
	r.offerFrom(t, devCarol)
	if !r.sawStart() {
		t.Fatal("the whisper did not start (control)")
	}
	if err := r.alice.app.GroupTimeout(ctx, r.id, r.carol.nodeHex(), 10); err != nil {
		t.Fatal(err)
	}
	r.w.drain()
	waitEnd(t, r)
}

func waitEnd(t *testing.T, r *ctlRig) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if r.phase("end") > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the whisper did not end: %+v", r.events.got)
}

// R16 and acceptance 4: leaving the call erases the key: nothing is announced and an offer is not taken.
func TestLeavingTheCallErasesTheWhisperKey(t *testing.T) {
	r := newCtlRig(t)
	if wv, wk := r.ctl.WhisperAnnounce(r.call.CallID); wv != 1 || wk == "" {
		t.Fatalf("announce in the call = %d %q", wv, wk)
	}
	if err := r.calls.Leave(); err != nil {
		t.Fatal(err)
	}
	if wv, wk := r.ctl.WhisperAnnounce(r.call.CallID); wv != 0 || wk != "" {
		t.Fatalf("announce after leaving = %d %q, want nothing", wv, wk)
	}
	r.pastHeardRule()
	r.offer(t)
	if r.sawStart() {
		t.Fatal("an offer sealed to the erased key started a whisper")
	}
}

// acceptance 10: wv is announced only once the page said it negotiated the whisper line.
func TestWvWaitsForTheLineTheBridgeNegotiated(t *testing.T) {
	r := newCtlRig(t)
	r.ctl.SetLine(false)
	if wv, _ := r.ctl.WhisperAnnounce(r.call.CallID); wv != 0 {
		t.Fatal("wv announced without the line")
	}
	r.ctl.SetLine(true)
	if wv, _ := r.ctl.WhisperAnnounce(r.call.CallID); wv != 1 {
		t.Fatal("wv not announced with the line")
	}
}

// acceptance 12: Press checks the whisperer's own right and the room's switch before it touches anything.
func TestPressChecksTheRoomSwitchAndTheOwnRight(t *testing.T) {
	r := newCtlRig(t)
	devHex := func() string { b := devAlice; return hexOf(b[:]) }()
	sendCallWire(t, r.w, r.alice, r.bob, `{"v":1,"k":"rcfg","g":"`+r.id+`","r":"room","c":"`+r.call.CallID+`","s":{"whisper":false}}`)
	r.w.drain()
	err := r.ctl.Press(context.Background(), devHex)
	if !errors.Is(err, app.ErrWhisperOff) {
		t.Fatalf("Press with the switch off: %v, want ErrWhisperOff", err)
	}
	if r.calls.Manager().Whispering() {
		t.Fatal("the gate was set by a press the room does not allow")
	}
}

func TestPressRefusedForAMutedMember(t *testing.T) {
	r := newCtlRig(t)
	if err := r.alice.app.GroupTimeout(context.Background(), r.id, r.bob.nodeHex(), 10); err != nil {
		t.Fatal(err)
	}
	r.w.drain()
	err := r.ctl.Press(context.Background(), hexOf(devAlice[:]))
	if !errors.Is(err, app.ErrWhisperOff) {
		t.Fatalf("Press by a muted member: %v, want ErrWhisperOff", err)
	}
	if r.calls.Manager().Whispering() {
		t.Fatal("the gate was set for a muted member")
	}
}

func hexOf(b []byte) string { return hex.EncodeToString(b) }
