package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// ---- scrawls over a stream (MSG-FUN-4) and running comments (MSG-DANMAKU-1) ----------------------------------
//
// Both are types of the registry of call events: the receiver judges the size, the rate, who may send, and the
// room's switch; neither is written to the log.

func segPoints(n int) []app.ScrawlPoint {
	pts := make([]app.ScrawlPoint, n)
	for i := range pts {
		pts[i] = app.ScrawlPoint{T: i * 40, X: 100 + i*20, Y: 2000 + i*10}
	}
	return pts
}

// scrawlWire is a segment as a modified client would put it on the wire, whatever the node would send.
func scrawlWire(id, callID string, w int, pts []app.ScrawlPoint) string {
	enc := make([]chatpb.DoodlePoint, len(pts))
	for i, p := range pts {
		enc[i] = chatpb.DoodlePoint{T: int64(p.T), X: p.X, Y: p.Y, Pressure: 128}
	}
	return `{"v":1,"k":"scrawl","g":"` + id + `","r":"room","c":"` + callID + `","e":{"w":` + strconv.Itoa(w) + `,"p":"` + chatpb.EncodeDoodlePoints(enc) + `"}}`
}

func danmakuWire(id, callID, text, tone string) string {
	t := ""
	if tone != "" {
		t = `,"tone":"` + tone + `"`
	}
	return `{"v":1,"k":"danmaku","g":"` + id + `","r":"room","c":"` + callID + `","e":{"text":"` + text + `"` + t + `}}`
}

func TestAScrawlSegmentReachesTheCallInTheSendersColourAndNotTheLog(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	c := roomWithCall(t, w, ns, id)
	evB, stopB := callEvents(bob)
	defer stopB()
	evC, stopC := callEvents(carol)
	defer stopC()
	counts := func(n *gNode) int { return len(n.eng.Log().Export(convlog.Group(id), 1<<30)) }
	before := counts(bob)
	pts := segPoints(8)
	if err := alice.app.SendRoomScrawl(ctx, id, "room", c.CallID, 2, pts); err != nil {
		t.Fatalf("send: %v", err)
	}
	w.drain()
	for name, ev := range map[string]*evLog{"bob": evB, "carol": evC} {
		got := ev.of("callscrawl")
		if len(got) != 1 || got[0].Scrawl == nil || got[0].From != alice.nodeHex() || got[0].Room != "room" {
			t.Fatalf("%s: %+v", name, ev.got)
		}
		s := got[0].Scrawl
		if s.Width != 2 || len(s.Points) != 8 || s.Points[3] != pts[3] {
			t.Fatalf("%s: the segment changed on the way: %+v", name, s)
		}
		if s.Color != app.ScrawlColor(alice.nodeHex()) || s.Color < 2 || s.Color > 11 {
			t.Fatalf("%s: colour %d, the receiver's rule gives %d", name, s.Color, app.ScrawlColor(alice.nodeHex()))
		}
	}
	if counts(bob) != before {
		t.Fatal("a scrawl was written to the log")
	}
}

func TestEveryPersonHasOneColourAndItIsNotTheSendersChoice(t *testing.T) {
	// the rule of the spec: 2 + FNV-1a-32 of the node ID mod 10, vectors that the screen's code shares
	for hexID, want := range map[string]int{
		strings.Repeat("00", 32): 7,
		"000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f": 9,
		strings.Repeat("ff", 32): 9,
	} {
		if got := app.ScrawlColor(hexID); got != want {
			t.Fatalf("colour of %s...: %d, want %d", hexID[:8], got, want)
		}
	}
}

func TestAModifiedClientSendingTenTimesTheScrawlRateDrawsAtMostTheRate(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	c := roomWithCall(t, w, ns, id)
	evB, stop := callEvents(bob)
	defer stop()
	for i := 0; i < 50; i++ { // ten times the rate of five segments in a second
		sendCallWire(t, w, alice, bob, scrawlWire(id, c.CallID, 2, segPoints(6)))
	}
	w.drain()
	if got := len(evB.of("callscrawl")); got != 5 {
		t.Fatalf("fifty segments in one instant drew %d, want the rate of 5", got)
	}
	w.clk.off.Add(int64(time.Second))
	sendCallWire(t, w, alice, bob, scrawlWire(id, c.CallID, 2, segPoints(6)))
	w.drain()
	if got := len(evB.of("callscrawl")); got != 6 {
		t.Fatalf("after the window bob drew %d, want 6", got)
	}
}

func TestAScrawlSegmentOutsideTheLimitsIsDroppedWhole(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	c := roomWithCall(t, w, ns, id)
	evB, stop := callEvents(bob)
	defer stop()
	bad := map[string]string{
		"25 points":       scrawlWire(id, c.CallID, 2, segPoints(25)),
		"width 4":         scrawlWire(id, c.CallID, 4, segPoints(3)),
		"width 0":         scrawlWire(id, c.CallID, 0, segPoints(3)),
		"x off the frame": scrawlWire(id, c.CallID, 2, []app.ScrawlPoint{{T: 0, X: 4096, Y: 5}}),
		"time too long":   scrawlWire(id, c.CallID, 2, []app.ScrawlPoint{{T: 2001, X: 5, Y: 5}}),
		"no points":       `{"v":1,"k":"scrawl","g":"` + id + `","r":"room","c":"` + c.CallID + `","e":{"w":2,"p":""}}`,
		"not base64":      `{"v":1,"k":"scrawl","g":"` + id + `","r":"room","c":"` + c.CallID + `","e":{"w":2,"p":"!!!"}}`,
		"no payload":      `{"v":1,"k":"scrawl","g":"` + id + `","r":"room","c":"` + c.CallID + `"}`,
		"payload array":   `{"v":1,"k":"scrawl","g":"` + id + `","r":"room","c":"` + c.CallID + `","e":[1,2]}`,
		"too big":         `{"v":1,"k":"scrawl","g":"` + id + `","r":"room","c":"` + c.CallID + `","e":{"w":2,"p":"` + strings.Repeat("A", 600) + `"}}`,
	}
	for name, wire := range bad {
		sendCallWire(t, w, alice, bob, wire)
		w.clk.off.Add(int64(2 * time.Second)) // never the rate that drops it
		w.drain()
		if got := len(evB.of("callscrawl")); got != 0 {
			t.Fatalf("%s: drawn (%d)", name, got)
		}
	}
	// the node does not send what a receiver would drop
	ctx := context.Background()
	if err := alice.app.SendRoomScrawl(ctx, id, "room", c.CallID, 2, segPoints(25)); err == nil {
		t.Fatal("sent 25 points")
	}
	if err := alice.app.SendRoomScrawl(ctx, id, "room", c.CallID, 9, segPoints(3)); err == nil {
		t.Fatal("sent width 9")
	}
	if err := alice.app.SendRoomScrawl(ctx, id, "room", c.CallID, 2, nil); err == nil {
		t.Fatal("sent no points")
	}
}

func TestAScrawlFromANonMemberOfTheCallIsDropped(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	c := roomWithCall(t, w, []*gNode{alice, bob}, id)
	evB, stop := callEvents(bob)
	defer stop()
	sendCallWire(t, w, carol, bob, scrawlWire(id, c.CallID, 2, segPoints(4)))
	sendCallWire(t, w, carol, bob, danmakuWire(id, c.CallID, "hi", ""))
	w.drain()
	if len(evB.got) != 0 {
		t.Fatalf("events of a non-member were drawn: %+v", evB.got)
	}
	if err := carol.app.SendRoomScrawl(context.Background(), id, "room", c.CallID, 2, segPoints(4)); !errors.Is(err, app.ErrNoCall) {
		t.Fatalf("a non-member sent a scrawl: %v", err)
	}
}

func TestTheRoomsSwitchTurnsScrawlsAndCommentsOffAndALateMemberSeesIt(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	c := roomWithCall(t, w, []*gNode{alice, bob}, id)
	if err := bob.app.SetRoomSwitch(ctx, id, "room", "scrawl", false); !errors.Is(err, app.ErrNoRight) {
		t.Fatalf("a plain member switched scrawls off: %v", err)
	}
	if err := alice.app.SetRoomSwitch(ctx, id, "room", "scrawl", false); err != nil {
		t.Fatal(err)
	}
	if err := alice.app.SetRoomSwitch(ctx, id, "room", "danmaku", false); err != nil {
		t.Fatal(err)
	}
	w.drain()
	evB, stopB := callEvents(bob)
	defer stopB()
	if err := alice.app.SendRoomScrawl(ctx, id, "room", c.CallID, 2, segPoints(3)); err == nil {
		t.Fatal("a scrawl was sent into a room that has them off")
	}
	if err := alice.app.SendRoomDanmaku(ctx, id, "room", c.CallID, "hello", ""); err == nil {
		t.Fatal("a comment was sent into a room that has them off")
	}
	sendCallWire(t, w, alice, bob, scrawlWire(id, c.CallID, 2, segPoints(3)))
	sendCallWire(t, w, alice, bob, danmakuWire(id, c.CallID, "hello", ""))
	w.drain()
	if len(evB.of("callscrawl"))+len(evB.of("calldanmaku")) != 0 {
		t.Fatalf("the room's switch was ignored by the receiver: %+v", evB.got)
	}
	// carol enters late: she learns both switches, and her own node drops what a modified client sends her
	evC, stopC := callEvents(carol)
	defer stopC()
	if err := carol.app.KeepGroupCallAlive(ctx, id, "room", c.CallID, c.Coordinator); err != nil {
		t.Fatal(err)
	}
	w.drain()
	sw := carol.app.RoomSwitches(id, "room")
	if !hasOff(sw, "scrawl") || !hasOff(sw, "danmaku") {
		t.Fatalf("a late member did not learn the switches: %+v", sw)
	}
	sendCallWire(t, w, bob, carol, scrawlWire(id, c.CallID, 2, segPoints(3)))
	sendCallWire(t, w, bob, carol, danmakuWire(id, c.CallID, "hello", ""))
	w.drain()
	if len(evC.of("callscrawl"))+len(evC.of("calldanmaku")) != 0 {
		t.Fatalf("a late member drew what the room had switched off: %+v", evC.got)
	}
	// and the moderator can turn them on again
	if err := alice.app.SetRoomSwitch(ctx, id, "room", "scrawl", true); err != nil {
		t.Fatal(err)
	}
	w.drain()
	sendCallWire(t, w, alice, bob, scrawlWire(id, c.CallID, 2, segPoints(3)))
	w.drain()
	if got := len(evB.of("callscrawl")); got != 1 {
		t.Fatalf("after the switch went on bob drew %d, want 1", got)
	}
}

func TestARunningCommentReachesTheCallWithItsToneAndNotTheLog(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	c := roomWithCall(t, w, ns, id)
	evB, stop := callEvents(bob)
	defer stop()
	counts := func(n *gNode) int { return len(n.eng.Log().Export(convlog.Group(id), 1<<30)) }
	before := counts(bob)
	if err := alice.app.SendRoomDanmaku(ctx, id, "room", c.CallID, "  это был бой  ", "shout"); err != nil {
		t.Fatalf("send: %v", err)
	}
	w.drain()
	got := evB.of("calldanmaku")
	if len(got) != 1 || got[0].Danmaku == nil || got[0].Danmaku.Text != "это был бой" || got[0].Danmaku.Tone != "shout" || got[0].From != alice.nodeHex() {
		t.Fatalf("%+v", evB.got)
	}
	// an unknown tone is a comment without a tone, not a refusal
	w.clk.off.Add(int64(2 * time.Second))
	sendCallWire(t, w, alice, bob, danmakuWire(id, c.CallID, "hello", "opera"))
	w.drain()
	got = evB.of("calldanmaku")
	if len(got) != 2 || got[1].Danmaku.Tone != "" || got[1].Danmaku.Text != "hello" {
		t.Fatalf("%+v", evB.got)
	}
	if counts(bob) != before {
		t.Fatal("a running comment was written to the log")
	}
}

func TestARunningCommentIsAtMostSixtyCharactersOnOneLine(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	c := roomWithCall(t, w, ns, id)
	evB, stop := callEvents(bob)
	defer stop()
	sixty := strings.Repeat("ы", 60)
	for name, text := range map[string]string{
		"sixty-one": sixty + "я",
		"empty":     "   ",
		"newline":   `a\nb`,
		"control":   `a\u0007b`,
		"bidi":      `a‮b`,
		"isolate":   `a⁦b`,
		"separator": `a b`,
	} {
		sendCallWire(t, w, alice, bob, danmakuWire(id, c.CallID, text, ""))
		w.clk.off.Add(int64(2 * time.Second))
		w.drain()
		if got := len(evB.of("calldanmaku")); got != 0 {
			t.Fatalf("%s: drawn", name)
		}
	}
	// exactly sixty is a comment
	sendCallWire(t, w, alice, bob, danmakuWire(id, c.CallID, sixty, ""))
	w.drain()
	if got := len(evB.of("calldanmaku")); got != 1 {
		t.Fatalf("sixty characters: %d", got)
	}
	// the node itself does not send what a receiver would drop
	w.clk.off.Add(int64(2 * time.Second))
	if err := alice.app.SendRoomDanmaku(ctx, id, "room", c.CallID, sixty+"я", ""); err == nil {
		t.Fatal("sent sixty-one characters")
	}
	if err := alice.app.SendRoomDanmaku(ctx, id, "room", c.CallID, "a‮b", ""); err == nil {
		t.Fatal("sent a bidirectional override")
	}
}

func TestAModifiedClientSendingTenTimesTheCommentRateDrawsAtMostTheRate(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	c := roomWithCall(t, w, ns, id)
	evB, stop := callEvents(bob)
	defer stop()
	for i := 0; i < 10; i++ {
		sendCallWire(t, w, alice, bob, danmakuWire(id, c.CallID, "spam", ""))
	}
	w.drain()
	if got := len(evB.of("calldanmaku")); got != 1 {
		t.Fatalf("ten comments in one instant drew %d, want 1", got)
	}
	// another person is not held back; the same person after two seconds is not either
	if err := carol.app.SendRoomDanmaku(ctx, id, "room", c.CallID, "me too", ""); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if got := len(evB.of("calldanmaku")); got != 2 {
		t.Fatalf("another person was held back: %d", got)
	}
	if err := alice.app.SendRoomDanmaku(ctx, id, "room", c.CallID, "one", ""); err != nil {
		t.Fatalf("the first comment of alice's own: %v", err)
	}
	if err := alice.app.SendRoomDanmaku(ctx, id, "room", c.CallID, "again", ""); !errors.Is(err, app.ErrEventTooFast) {
		t.Fatalf("a second comment at once: %v", err)
	}
	w.clk.off.Add(int64(2 * time.Second))
	if err := alice.app.SendRoomDanmaku(ctx, id, "room", c.CallID, "again", ""); err != nil {
		t.Fatalf("after the pause: %v", err)
	}
}

// ---- the tails of the acceptance of MSG-FUN-4 and MSG-DANMAKU-1 -----------------------------------------------

// T1: the real chain. A call event is consumed by OnIncoming (the entry of every incoming message of the app):
// when OnGroupCall let one fall through, it would reach the log of a chat. The test asks the chain itself
// and checks that nothing was written.
func TestEveryCallEventIsConsumedByTheIncomingChainAndLeavesTheLogAlone(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	c := roomWithCall(t, w, ns, id)
	counts := func() map[string]int {
		out := map[string]int{"group": len(bob.eng.Log().Export(convlog.Group(id), 1<<30))}
		for _, o := range ns {
			if o != bob {
				out["dm:"+o.nodeHex()[:8]] = len(bob.eng.Log().Export(bob.eng.DM(o.pub), 1<<30))
			}
		}
		return out
	}
	before := counts()
	wires := map[string]string{
		"throw":         throwWire(id, c.CallID, peerOf(bob), "tomato"),
		"scrawl":        scrawlWire(id, c.CallID, 2, segPoints(6)),
		"scrawl bad":    scrawlWire(id, c.CallID, 9, segPoints(6)),
		"danmaku":       danmakuWire(id, c.CallID, "привет", "joy"),
		"danmaku bad":   danmakuWire(id, c.CallID, `a​b`, ""),
		"rcfg":          `{"v":1,"k":"rcfg","g":"` + id + `","r":"room","c":"` + c.CallID + `","s":{"scrawl":false}}`,
		"tcfg":          `{"v":1,"k":"tcfg","g":"` + id + `","r":"room","c":"` + c.CallID + `","x":true}`,
		"unknown kind":  `{"v":1,"k":"doodle9","g":"` + id + `","r":"room","c":"` + c.CallID + `","e":{"x":1}}`,
		"not json":      `{{{`,
		"wrong version": `{"v":2,"k":"scrawl","g":"` + id + `","r":"room","c":"` + c.CallID + `"}`,
		"too big":       `{"v":1,"k":"danmaku","g":"` + id + `","r":"room","c":"` + c.CallID + `","e":{"text":"` + strings.Repeat("a", 3000) + `"}}`,
		"unknown room":  `{"v":1,"k":"throw","g":"` + id + `","r":"nope","c":"` + c.CallID + `"}`,
		"unknown group": `{"v":1,"k":"throw","g":"nope","r":"room","c":"` + c.CallID + `"}`,
	}
	for name, wire := range wires {
		w.clk.off.Add(int64(3 * time.Second))
		pm := &chatpb.PersonalMessageProto{Metadata: "fogcall2:" + wire}
		if !bob.app.OnIncoming(ctx, alice.node, pm) {
			t.Fatalf("%s: a call event fell through the incoming chain (it would reach a chat)", name)
		}
	}
	w.drain()
	after := counts()
	for k, v := range before {
		if after[k] != v {
			t.Fatalf("the log %s changed: %d -> %d", k, v, after[k])
		}
	}
}

// T2: the colour is the sender's, by the receiver's rule, and two people have their own: a receiver that gave
// everybody one colour would fail here.
func TestTwoSendersAreDrawnInTheirOwnColours(t *testing.T) {
	w, ns, id := team(t, 5)
	c := roomWithCall(t, w, ns, id)
	recv := ns[0]
	ev, stop := callEvents(recv)
	defer stop()
	colours := map[int]bool{}
	for _, s := range ns[1:] {
		w.clk.off.Add(int64(2 * time.Second))
		sendCallWire(t, w, s, recv, scrawlWire(id, c.CallID, 2, segPoints(4)))
		w.drain()
		colours[app.ScrawlColor(s.nodeHex())] = true
	}
	got := ev.of("callscrawl")
	if len(got) != 4 {
		t.Fatalf("%d segments, want 4", len(got))
	}
	seen := map[int]bool{}
	for _, e := range got {
		if e.Scrawl.Color != app.ScrawlColor(e.From) {
			t.Fatalf("a segment of %s has colour %d, the rule gives %d", e.From[:8], e.Scrawl.Color, app.ScrawlColor(e.From))
		}
		seen[e.Scrawl.Color] = true
	}
	if len(colours) < 2 {
		t.Skip("four random node IDs gave one colour (a one in ten thousand chance): nothing to tell apart")
	}
	if len(seen) != len(colours) {
		t.Fatalf("the screen got %d colours for %d people: %+v", len(seen), len(colours), seen)
	}
}

// T3: a scrawl has no pressure: the spec says it MUST be 128, and a segment with another value is dropped.
func TestAScrawlSegmentWithAPressureOtherThan128IsDropped(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	c := roomWithCall(t, w, ns, id)
	evB, stop := callEvents(bob)
	defer stop()
	for _, pressure := range []int{0, 100, 127, 129, 255} {
		enc := chatpb.EncodeDoodlePoints([]chatpb.DoodlePoint{{T: 0, X: 10, Y: 10, Pressure: pressure}, {T: 40, X: 20, Y: 20, Pressure: pressure}})
		sendCallWire(t, w, alice, bob, `{"v":1,"k":"scrawl","g":"`+id+`","r":"room","c":"`+c.CallID+`","e":{"w":2,"p":"`+enc+`"}}`)
		w.clk.off.Add(int64(2 * time.Second))
		w.drain()
		if got := len(evB.of("callscrawl")); got != 0 {
			t.Fatalf("pressure %d was drawn", pressure)
		}
	}
	sendCallWire(t, w, alice, bob, scrawlWire(id, c.CallID, 2, segPoints(3)))
	w.drain()
	if got := len(evB.of("callscrawl")); got != 1 {
		t.Fatalf("pressure 128 was not drawn: %d", got)
	}
}

// T5: a comment shows something: no invisible formatting characters, no run of combining marks that grows a
// letter out of its track, no text that is only marks.
func TestARunningCommentShowsSomethingVisibleAndSmall(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	c := roomWithCall(t, w, ns, id)
	evB, stop := callEvents(bob)
	defer stop()
	u := func(rs ...rune) string { return string(rs) } // the characters by number: they are invisible in a source file
	bad := map[string]string{
		"zero width space":        "a" + u(0x200b) + "b",
		"zero width joiner alone": u(0x200d),
		"left-to-right mark":      "a" + u(0x200e) + "b",
		"word joiner":             "a" + u(0x2060) + "b",
		"soft hyphen":             "a" + u(0x00ad) + "b",
		"byte order mark":         "a" + u(0xfeff) + "b",
		"arabic letter mark":      "a" + u(0x061c) + "b",
		"only marks":              u(0x301, 0x301, 0x301),
		"zalgo":                   "a" + u(0x300, 0x301, 0x302, 0x303, 0x304, 0x305),
		"nothing visible":         u(0x200b, 0x200b, 0x200b),
	}
	for name, text := range bad {
		sendCallWire(t, w, alice, bob, `{"v":1,"k":"danmaku","g":"`+id+`","r":"room","c":"`+c.CallID+`","e":{"text":`+jsonString(text)+`}}`)
		w.clk.off.Add(int64(2 * time.Second))
		w.drain()
		if got := len(evB.of("calldanmaku")); got != 0 {
			t.Fatalf("%s: drawn", name)
		}
	}
	good := map[string]string{
		"plain":                       "привет",
		"й written as two characters": "и" + u(0x306),
		"emoji with a joiner":         u(0x1f468, 0x200d, 0x1f469, 0x200d, 0x1f467),
		"emoji with a selector":       u(0x2764, 0xfe0f),
		"two marks on a letter":       "a" + u(0x301, 0x302),
	}
	n := 0
	for name, text := range good {
		sendCallWire(t, w, alice, bob, `{"v":1,"k":"danmaku","g":"`+id+`","r":"room","c":"`+c.CallID+`","e":{"text":`+jsonString(text)+`}}`)
		w.clk.off.Add(int64(2 * time.Second))
		w.drain()
		n++
		if got := len(evB.of("calldanmaku")); got != n {
			t.Fatalf("%s: not drawn (%d of %d)", name, got, n)
		}
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
