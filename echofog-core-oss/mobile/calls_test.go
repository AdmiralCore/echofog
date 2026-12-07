package mobile

import (
	"context"
	"encoding/json"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/pion/rtp"
	"github.com/pion/sdp/v3"
	"github.com/pion/webrtc/v4"
)

type inviteView struct {
	CallID      string `json:"callId"`
	Coordinator string `json:"coordinator"`
}

type rosterView struct {
	CallID  string   `json:"callId"`
	Self    string   `json:"self"`
	Members []string `json:"members"`
}

type slotView struct {
	Slot   string `json:"slot"`
	Kind   string `json:"kind"`
	Peer   string `json:"peer"`
	Active bool   `json:"active"`
}

// callEvents are the events of calls the page got, by their name.
func callEvents(cb *appCallbacks, name string) []map[string]any {
	var out []map[string]any
	for _, j := range cb.all() {
		var e map[string]any
		if json.Unmarshal([]byte(j), &e) != nil {
			continue
		}
		if ev, _ := e["event"].(string); ev == name {
			data, _ := e["data"].(map[string]any)
			out = append(out, data)
		}
	}
	return out
}

// allowedCallData is all an event of a call may carry: identifiers and flags, no text and no address.
var allowedCallData = map[string][]string{
	"call:incoming":   {"callId", "coordinator", "from", "timestamp"},
	"call:missed":     {"callId", "coordinator", "from", "timestamp"},
	"call:elsewhere":  {"callId", "coordinator", "from", "timestamp"},
	"call:media_slot": {"slot", "kind", "peer", "streamId", "active"},
	"call:roster":     {"callId", "self", "coordinator", "members", "streams"},
	"call:media_link": {"up"},
}

func checkCallEvents(t *testing.T, cb *appCallbacks, secrets ...string) {
	t.Helper()
	for _, j := range cb.all() {
		var e map[string]any
		if err := json.Unmarshal([]byte(j), &e); err != nil {
			t.Fatalf("event %q: %v", j, err)
		}
		name, _ := e["event"].(string)
		if !strings.HasPrefix(name, "call:") {
			continue
		}
		allowed, known := allowedCallData[name]
		if !known {
			t.Errorf("an event of a call the page does not know: %s", name)
			continue
		}
		for k := range e {
			if !slices.Contains([]string{"source", "kind", "event", "data"}, k) {
				t.Errorf("%s carries %q beside its data", name, k)
			}
		}
		data, _ := e["data"].(map[string]any)
		for k := range data {
			if !slices.Contains(allowed, k) {
				t.Errorf("%s carries %q", name, k)
			}
		}
		for _, s := range append(secrets, "fogcall://", "echofog://", "://") {
			if strings.Contains(j, s) {
				t.Errorf("%s carries %q: %s", name, s, j)
			}
		}
	}
}

// hostAddrs are the addresses of this machine that a phone's host would report: not loopback, not link-local.
func hostAddrs(t *testing.T) []string {
	t.Helper()
	all, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, a := range all {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
			out = append(out, n.IP.String())
		}
	}
	if len(out) == 0 {
		t.Skip("this machine has no address beside loopback: the media bridge has nothing to offer")
	}
	return out
}

// page plays the web view on the loopback of the media bridge: it answers the offer, and sends a microphone.
type pageUI struct {
	pc   *webrtc.PeerConnection
	mic  *webrtc.TrackLocalStaticRTP
	mu   sync.Mutex
	got  int
	stop chan struct{}
}

func newPageUI(t *testing.T, offer string) (*pageUI, string) {
	t.Helper()
	me := &webrtc.MediaEngine{}
	if err := me.RegisterDefaultCodecs(); err != nil {
		t.Fatal(err)
	}
	for _, k := range []webrtc.RTPCodecType{webrtc.RTPCodecTypeAudio, webrtc.RTPCodecTypeVideo} {
		if err := me.RegisterHeaderExtension(webrtc.RTPHeaderExtensionCapability{URI: sdp.SDESMidURI}, k); err != nil {
			t.Fatal(err)
		}
	}
	pc, err := webrtc.NewAPI(webrtc.WithMediaEngine(me)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	ui := &pageUI{pc: pc, stop: make(chan struct{})}
	t.Cleanup(func() { close(ui.stop); _ = pc.Close() })
	pc.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		for {
			if _, _, err := tr.ReadRTP(); err != nil {
				return
			}
			ui.mu.Lock()
			ui.got++
			ui.mu.Unlock()
		}
	})
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
		t.Fatalf("the offer of the bridge: %v", err)
	}
	if ui.mic, err = webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus}, "mic", "page"); err != nil {
		t.Fatal(err)
	}
	if _, err := pc.AddTrack(ui.mic); err != nil {
		t.Fatal(err)
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		t.Fatal(err)
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(answer); err != nil {
		t.Fatal(err)
	}
	<-gathered
	return ui, pc.LocalDescription().SDP
}

// speak sends 20 ms packets that stand for Opus until the test ends: there is no sound here.
func (u *pageUI) speak() {
	go func() {
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for seq := uint16(1); ; seq++ {
			select {
			case <-u.stop:
				return
			case <-tick.C:
			}
			_ = u.mic.WriteRTP(&rtp.Packet{
				Header:  rtp.Header{Version: 2, SequenceNumber: seq, Timestamp: uint32(seq) * 960, SSRC: 7},
				Payload: []byte{0xfc, 1, 2, 3, 4, 5, 6, 7},
			})
		}
	}()
}

func (u *pageUI) heard() int { u.mu.Lock(); defer u.mu.Unlock(); return u.got }

// hostCall calls a screen name on the node that stands for the computer.
func hostCall[T any](t *testing.T, host *instance, name string, args ...any) T {
	t.Helper()
	if args == nil {
		args = []any{}
	}
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := host.methods.Call(ctx, name, raw)
	if err != nil {
		t.Fatalf("%s on the computer: %v", name, err)
	}
	var out T
	if err := json.Unmarshal(res, &out); err != nil {
		t.Fatalf("%s on the computer answered %q: %v", name, res, err)
	}
	return out
}

// phoneAndComputer starts a phone and the node that calls it. contact says whether the phone has the computer as
// a contact; the computer has the phone's link either way.
func phoneAndComputer(t *testing.T, contact bool) (host *instance, cb *appCallbacks, phone, computer string) {
	t.Helper()
	addrs := hostAddrs(t)
	host, line := entryHost(t)
	cb = newAppCallbacks()
	cb.setAddrs(strings.Join(addrs, "\n") + "\n127.0.0.1\n")
	startApp(t, t.TempDir(), cb, &xorStore{}, "")
	t.Cleanup(func() { _ = Stop() })
	must[any](t, "SetCountry", "de")
	must[any](t, "AddBootstrapNode", line)
	phone = call(t, "self", "{}")["node"].(string)
	var own string
	eventually(t, "the phone has a contact link", func() bool {
		st := must[map[string]any](t, "GetAccessStatus")
		own, _ = st["link"].(string)
		return strings.HasPrefix(own, "echofog://")
	})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if contact {
		theirs, err := host.app.ContactLink(ctx)
		if err != nil {
			t.Fatal(err)
		}
		computer = must[contactView](t, "AddContactByKey", theirs.URL, "Компьютер").PeerID
	}
	if _, err := host.app.AddByLink(ctx, own); err != nil {
		t.Fatal(err)
	}
	return host, cb, phone, computer
}

// A computer calls the phone: the invitation rings, the phone answers, hears the computer on a slot and leaves.
// No sound: the packets only stand for it.
func TestTheComputerCallsThePhone(t *testing.T) {
	host, cb, phone, computer := phoneAndComputer(t, true)
	// In a call a person is named by the device that is in it; the chat names the person.
	device, ownDevice := host.calls.Self().String(), cur.calls.Self().String()
	inv := hostCall[inviteView](t, host, "InviteToCall", phone)
	if inv.CallID == "" || inv.Coordinator != device {
		t.Fatalf("InviteToCall = %+v, the computer calls as %s", inv, device)
	}
	eventually(t, "the phone rings", func() bool { return len(callEvents(cb, "call:incoming")) > 0 })
	ring := callEvents(cb, "call:incoming")[0]
	if ring["callId"] != inv.CallID || ring["coordinator"] != device || ring["from"] != computer {
		t.Fatalf("call:incoming = %v", ring)
	}

	pcUI, pcAnswer := newPageUI(t, hostCall[string](t, host, "JoinRoom", inv.CallID, inv.Coordinator))
	hostCall[any](t, host, "SubmitCallAnswer", pcAnswer)
	pcUI.speak()

	offer := must[string](t, "JoinRoom", inv.CallID, inv.Coordinator)
	if !strings.Contains(offer, "a=candidate") {
		t.Fatal("the offer of the phone's bridge has no candidate: the addresses of the host did not reach it")
	}
	ui, answer := newPageUI(t, offer)
	must[any](t, "SubmitCallAnswer", answer)
	ui.speak()

	eventually(t, "both are in the call", func() bool {
		r := must[rosterView](t, "GetCallRoster")
		return r.CallID != "" && slices.Contains(r.Members, device) && r.Self == ownDevice && len(r.Members) == 2
	})
	eventually(t, "the page is told who is in the call", func() bool {
		for _, r := range callEvents(cb, "call:roster") {
			if m, _ := r["members"].([]any); slices.Contains(m, any(device)) {
				return true
			}
		}
		return false
	})
	eventually(t, "the computer is heard on a slot", func() bool {
		return slices.ContainsFunc(must[[]slotView](t, "GetCallSlots"), func(s slotView) bool {
			return s.Kind == "audio" && s.Peer == device && s.Active
		})
	})
	eventually(t, "the page is told of the slot", func() bool {
		return slices.ContainsFunc(callEvents(cb, "call:media_slot"), func(s map[string]any) bool {
			return s["peer"] == device && s["active"] == true
		})
	})
	eventually(t, "the computer's packets reach the phone's page", func() bool { return ui.heard() > 10 })
	eventually(t, "the phone's packets reach the computer's page", func() bool { return pcUI.heard() > 10 })
	eventually(t, "the page is told the link is up", func() bool {
		return slices.ContainsFunc(callEvents(cb, "call:media_link"), func(s map[string]any) bool { return s["up"] == true })
	})
	if !must[bool](t, "RequestCallKeyframe", "no-such-stream") {
		t.Fatal("a key picture was not asked in a call")
	}
	for _, name := range []string{"RestartCallBridge", "RebuildCallBridge"} {
		next := must[string](t, name)
		_, again := newPageUI(t, next)
		must[any](t, "SubmitCallAnswer", again)
	}

	must[any](t, "LeaveRoom")
	if r := must[rosterView](t, "GetCallRoster"); r.CallID != "" {
		t.Fatalf("still in the call: %+v", r)
	}
	if must[bool](t, "RequestCallKeyframe", "another-stream") {
		t.Fatal("a key picture was asked outside a call")
	}
	eventually(t, "the computer sees the phone gone", func() bool {
		return !slices.Contains(hostCall[rosterView](t, host, "GetCallRoster").Members, ownDevice)
	})
	checkCallEvents(t, cb, "127.0.0.1")
}

// Who may call the phone is "contacts": the invitation of one who is no longer among them rings nothing and
// leaves nothing, it is only counted. The computer is a contact first, so that the way is known to work.
func TestAStrangerDoesNotRingThePhone(t *testing.T) {
	host, cb, phone, computer := phoneAndComputer(t, true)
	ref := map[string]string{"kind": "dm", "id": computer}
	must[msgView](t, "ChatSend", ref, map[string]string{"text": "с телефона"})
	eventually(t, "the phone's message arrives", func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		p, err := host.app.ChatHistory(ctx, app.ChatRef{Kind: "dm", ID: phone}, "", 20)
		return err == nil && len(p.Messages) > 0
	})
	must[any](t, "DeleteContact", computer)
	before := cur.app.Ring().Strangers()
	hostCall[inviteView](t, host, "InviteToCall", phone) // a call signal, no message of the chat
	eventually(t, "the invitation arrives", func() bool { return cur.app.Ring().Strangers() > before })
	time.Sleep(time.Second) // a ring would follow at once
	for _, name := range []string{"call:incoming", "call:missed"} {
		if got := callEvents(cb, name); len(got) != 0 {
			t.Fatalf("a stranger rang: %s %v", name, got)
		}
	}
}

// Stopping the node ends the call it is in.
func TestStopEndsTheCall(t *testing.T) {
	_, line := entryHost(t)
	cb := newAppCallbacks()
	cb.setAddrs(strings.Join(hostAddrs(t), "\n") + "\n")
	startApp(t, t.TempDir(), cb, &xorStore{}, "")
	defer func() { _ = Stop() }()
	must[any](t, "SetCountry", "de")
	must[any](t, "AddBootstrapNode", line)
	self := call(t, "self", "{}")["node"].(string)
	must[string](t, "JoinRoom", strings.Repeat("ab", 16), self)
	phone := cur
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	if _, in := phone.calls.Manager().Snapshot(); in {
		t.Fatal("the call outlived the node")
	}
}

// While the phone is in a call the history between the devices of the account waits: the app is told.
func TestTheAppOfThePhoneKnowsOfACall(t *testing.T) {
	_, line := entryHost(t)
	cb := newAppCallbacks()
	cb.setAddrs(strings.Join(hostAddrs(t), "\n") + "\n")
	startApp(t, t.TempDir(), cb, &xorStore{}, "")
	defer func() { _ = Stop() }()
	must[any](t, "SetCountry", "de")
	must[any](t, "AddBootstrapNode", line)
	if cur.app.InCall() {
		t.Fatal("in a call before any")
	}
	self := call(t, "self", "{}")["node"].(string)
	must[string](t, "JoinRoom", strings.Repeat("ab", 16), self)
	if !cur.app.InCall() {
		t.Fatal("the app does not know of the call")
	}
	must[any](t, "LeaveRoom")
	if cur.app.InCall() {
		t.Fatal("still in a call after it")
	}
}
