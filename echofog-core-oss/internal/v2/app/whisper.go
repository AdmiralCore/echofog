package app

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/call/whisper"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// Whisper in a voice room (docs/protocol/v2/vwhisper.md). The members announce `wv` and `wk` in their call
// and alive messages (here, groupcall.go); this file is the app's side: what a member's announcement means,
// who may whisper to this node, the key of this node for the call, and the glue between the call layer
// (the gate of the room's microphone, the whisper line of the bridge), the whisper package and the screen.

const (
	// whisperVersion is the `wv` this build announces.
	whisperVersion = 1
	// whisperHeardAfter is how long a node that has just entered a call waits for the room's state before it
	// accepts whisper, when no moderator has announced it (vwhisper.md §10: one alive interval and jitter).
	whisperHeardAfter = 50 * time.Second
	// maxWhisperKeys bounds the keys kept per call.
	maxWhisperKeys = 512
)

// ErrWhisperOff: the room's switch is off, or this member may not speak in it.
var ErrWhisperOff = errors.New("app: whisper is off for this room or this member")

// SetLine tells the controller whether the page negotiated the whisper line of the bridge: `wv` is announced only
// then (vwhisper.md §7.3). An old page that does not know the line never says so, and so never announces.
func (w *WhisperCtl) SetLine(ok bool) { w.line.Store(ok) }

// ErrNoWhisper: whisper is not available on this node or in this call.
var ErrNoWhisper = errors.New("app: whisper is not available")

// whisperKey is the whisper key a member announced, with the sender timestamp of the message it came in.
type whisperKey struct {
	key [32]byte
	ts  int64
}

func init() { eventSwitches["whisper"] = true }

// WhisperAnnouncer is what the app asks for the `wv` and `wk` of its own call and alive messages.
type WhisperAnnouncer interface {
	// WhisperAnnounce returns wv (0: this node cannot whisper) and wk (base64url, no padding) for a call.
	WhisperAnnounce(callID string) (wv int, wk string)
}

type whisperHolder struct{ a WhisperAnnouncer }

// SetWhisperAnnouncer sets who tells the app what to announce (nil: nothing).
func (a *App) SetWhisperAnnouncer(w WhisperAnnouncer) { a.wh.Store(&whisperHolder{a: w}) }

func (a *App) whisperAnnounce(callID string) (int, string) {
	h := a.wh.Load()
	if h == nil || h.a == nil {
		return 0, ""
	}
	return h.a.WhisperAnnounce(callID)
}

// decodeWK reads a `wk` member: 43 characters of base64url that decode to 32 bytes.
func decodeWK(s string) ([32]byte, bool) {
	var out [32]byte
	if len(s) != 43 {
		return out, false
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(b) != 32 {
		return out, false
	}
	copy(out[:], b)
	return out, true
}

// noteWhisper keeps the whisper key a member announced: the key of the announcement with the greatest sender
// timestamp, never the latest to arrive, so that a late old announcement does not roll it back. A pair that is
// not valid (wv not 1, or wk not 32 bytes) is ignored, and so is a member that announces no key. Call with gc.mu
// held.
func (a *App) noteWhisper(g *gcall, w *callWire, fromHex string, ts int64, moderator bool) {
	if moderator {
		g.heardMod = true
	}
	if w.WV != whisperVersion {
		// a member that stops announcing whisper can no longer receive it, unless this is an older message
		if old, have := g.whisper[fromHex]; have && ts >= old.ts {
			delete(g.whisper, fromHex)
		}
		return
	}
	k, ok := decodeWK(w.WK)
	if !ok {
		return
	}
	if g.whisper == nil {
		g.whisper = map[string]whisperKey{}
	}
	if old, have := g.whisper[fromHex]; have && ts < old.ts {
		return
	}
	if _, have := g.whisper[fromHex]; !have && len(g.whisper) >= maxWhisperKeys {
		return
	}
	g.whisper[fromHex] = whisperKey{key: k, ts: ts}
}

// callByID finds the call this node knows by id. Call with gc.mu held.
func (a *App) callByID(callID string) (string, *gcall) {
	for key, g := range a.gc.m {
		if g != nil && g.CallID == callID {
			return key, g
		}
	}
	return "", nil
}

// WhisperKeyOf is the whisper key a member (a node ID in hex) announced in the call, if any.
func (a *App) WhisperKeyOf(callID, node string) ([]byte, bool) {
	a.gc.mu.Lock()
	defer a.gc.mu.Unlock()
	_, g := a.callByID(callID)
	if g == nil {
		return nil, false
	}
	k, ok := g.whisper[node]
	if !ok {
		return nil, false
	}
	return k.key[:], true
}

// WhisperAdmit is the cheap state of vwhisper.md §8 step 2 that belongs to the app: the sender is a node that
// announced itself in this call, is not blocked, may speak in the room, the room's switch `whisper` is on, and
// the node has heard the room's state (a moderator's announcement) or has been in the call for 50 s.
func (a *App) WhisperAdmit(callID, node string, enteredAt time.Time) bool {
	raw, err := hex.DecodeString(node)
	if err != nil || len(raw) != 32 || a.cfg.Convs == nil || a.cfg.Groups == nil {
		return false
	}
	var nodeID [32]byte
	copy(nodeID[:], raw)
	if a.blockedNode(nodeID) {
		return false
	}
	now := a.nowT()
	a.gc.mu.Lock()
	key, g := a.callByID(callID)
	if g == nil || g.in[node] == 0 {
		a.gc.mu.Unlock()
		return false
	}
	on := a.gc.switchOn(key, "whisper")
	heard := g.heardMod || now.Sub(enteredAt) >= whisperHeardAfter
	room := g.Room
	silent := a.stageSilences(g, key, node) // in a stage a listener's whisper is dropped by its target, silently (stage.md §6.2 item 2)
	a.gc.mu.Unlock()
	if !on || !heard || silent {
		return false
	}
	group, _, ok := strings.Cut(key, "\x00")
	if !ok {
		return false
	}
	l := a.cfg.Convs.Log()
	c := convlog.Group(group)
	if l.Open(c) != nil || !l.Participant(c, l.Self()) {
		return false
	}
	// the convlog knows a member by the peer ID of its public key, the call by its node ID
	for _, pub := range a.cfg.Groups.Members(c) {
		if convsync.NodeOf(pub) == nodeID {
			return l.RightsIn(c, types.PeerPubKeyToID(types.PeerPublicKey(pub)), room).Voice
		}
	}
	return false
}

// WhisperMayPress tells whether this node may whisper in the call now: the room's switch is on and this member
// may speak in the room (not muted by a moderator). It returns ErrWhisperOff otherwise.
func (a *App) WhisperMayPress(callID string) error {
	if a.cfg.Convs == nil {
		return ErrWhisperOff
	}
	a.gc.mu.Lock()
	key, g := a.callByID(callID)
	on := g != nil && a.gc.switchOn(key, "whisper")
	a.gc.mu.Unlock()
	if !on || a.stageMutedNow(callID) {
		return ErrWhisperOff // and a listener in a stage never whispers (stage.md §6.1)
	}
	group, room, ok := strings.Cut(key, "\x00")
	if !ok {
		return ErrWhisperOff
	}
	l := a.cfg.Convs.Log()
	c := convlog.Group(group)
	if l.Open(c) != nil || !l.Participant(c, l.Self()) || !l.RightsIn(c, l.Self(), room).Voice {
		return ErrWhisperOff
	}
	return nil
}

// WhisperSwitchOn tells whether the room's switch `whisper` is on for the call.
func (a *App) WhisperSwitchOn(callID string) bool {
	a.gc.mu.Lock()
	defer a.gc.mu.Unlock()
	key, g := a.callByID(callID)
	return g != nil && a.gc.switchOn(key, "whisper")
}

// emitWhisper gives the screen a callwhisper event (vwhisper.md §7.2): from is the whisperer's call peer (on v2
// a device ID, as the tiles of the call are keyed) in hex.
func (a *App) emitWhisper(callID, from, phase string) {
	a.gc.mu.Lock()
	key, g := a.callByID(callID)
	a.gc.mu.Unlock()
	if g == nil {
		return
	}
	group, room, _ := strings.Cut(key, "\x00")
	a.emitGroup(GroupEvent{Kind: "callwhisper", Group: group, Room: room, CallID: callID, From: from, Phase: phase})
}

// WhisperHost is what the app needs of the runtime for whisper, beyond a CallHost. A host that does not
// implement it has whisper off.
type WhisperHost interface {
	CallHost
	CallRoute() route.Route
	// WhisperPolicy tells whether a session may be opened for a whisper (proxy, anonymous mode).
	WhisperPolicy() whisper.Policy
	// WhisperLink is the live session with a device, without dialing.
	WhisperLink(device [32]byte) (route.Link, bool)
	// DialSession opens a session with a device through the node's own dial rules.
	DialSession(ctx context.Context, device [32]byte) error
	// NodeOfDevice is the account behind a device of a call member.
	NodeOfDevice(device [32]byte) ([32]byte, bool)
}

// WhisperCtl is the whisper of one node: the key for the call, the receiver and the service, and the glue.
type WhisperCtl struct {
	c    *Calls
	app  *App
	host WhisperHost

	mu        sync.Mutex
	key       *ecdh.PrivateKey
	callID    string
	enteredAt time.Time
	stop      context.CancelFunc
	frames    map[[8]byte]uint32 // played units per wid: the RTP numbering of the whisper track
	sound     bool               // this node shares a screen with system sound
	guard     string             // how that sound keeps the app's own audio out: "own-audio-excluded", "echo-cancel" or "none"
	deaf      bool
	line      atomic.Bool // the page negotiated the whisper line

	rcv *whisper.Receiver
	svc *whisper.Service
}

// EnableWhisper turns whisper on for the node when its host supports it. It returns nil otherwise.
func (c *Calls) EnableWhisper(a *App) *WhisperCtl {
	h, ok := c.host.(WhisperHost)
	if !ok || a == nil || !c.cm.WhisperSupported() {
		return nil
	}
	w := &WhisperCtl{c: c, app: a, host: h, frames: map[[8]byte]uint32{}}
	self := [32]byte(c.cfg.Self)
	cm := c.cm
	w.rcv = whisper.NewReceiver(whisper.Config{
		Self:   self,
		CallID: w.currentCall,
		Key:    w.currentKey,
		Epoch:  c.epoch,
		Now:    c.now,
		Admit:  w.admit,
		OnStart: func(e whisper.Event) {
			w.mu.Lock()
			delete(w.frames, e.WID)
			w.mu.Unlock()
			a.emitWhisper(w.currentCall(), hex.EncodeToString(e.From[:]), "start")
		},
		OnFrame: func(_ [32]byte, wid [8]byte, opus []byte) {
			w.mu.Lock()
			seq := w.frames[wid]
			w.frames[wid] = seq + 1
			w.mu.Unlock()
			_ = cm.PlayWhisper(opus, seq)
		},
		OnEnd: func(e whisper.Event) {
			w.mu.Lock()
			delete(w.frames, e.WID)
			w.mu.Unlock()
			a.emitWhisper(w.currentCall(), hex.EncodeToString(e.From[:]), "end")
		},
	})
	w.svc = whisper.NewService(whisper.ServiceConfig{
		Net: c.host.CallTransport(),
		Link: whisper.PolicyLinker{
			Links:  h.WhisperLink,
			Route:  h.CallRoute,
			Policy: h.WhisperPolicy,
			Dial:   h.DialSession,
		},
		Gate:   cm,
		CallID: w.currentCall,
		Self:   self,
		Epoch:  c.epoch,
		Now:    c.now,
		Seated: c.seated,
	})
	c.host.CallTransport().SetWhisperHandler(func(from [32]byte, payload []byte) { w.rcv.Handle(from, payload) })
	cm.OnWhisperRTP = func(opus []byte) { w.svc.Frame(opus) }
	c.wh = w
	a.SetWhisperAnnouncer(w)
	return w
}

// epoch is the key epoch of the call as this node knows it.
func (c *Calls) epoch() uint64 {
	s, ok := c.cm.Snapshot()
	if !ok {
		return 0
	}
	return s.Epoch
}

// seated tells whether a call peer holds a seat in the call as this node knows it.
func (c *Calls) seated(peer [32]byte) bool {
	s, ok := c.cm.Snapshot()
	if !ok {
		return false
	}
	for _, m := range s.Members {
		if [32]byte(m) == peer {
			return true
		}
	}
	return false
}

func (w *WhisperCtl) currentCall() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.callID
}

func (w *WhisperCtl) currentKey() *ecdh.PrivateKey {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.key
}

func (w *WhisperCtl) nodeHexOf(device [32]byte) string {
	n, ok := w.host.NodeOfDevice(device)
	if !ok {
		return ""
	}
	return hex.EncodeToString(n[:])
}

// admit is §8 step 2 for the receiver: the app's checks and the node's own state.
func (w *WhisperCtl) admit(peer [32]byte) bool {
	w.mu.Lock()
	callID, entered := w.callID, w.enteredAt
	blocked := w.deaf || (w.sound && w.guard != "own-audio-excluded")
	w.mu.Unlock()
	if callID == "" || blocked {
		return false
	}
	node := w.nodeHexOf(peer)
	return node != "" && w.app.WhisperAdmit(callID, node, entered)
}

// WhisperAnnounce implements WhisperAnnouncer: wv and wk of this node for the call it is in.
func (w *WhisperCtl) WhisperAnnounce(callID string) (int, string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.key == nil || w.callID != callID || callID == "" || !w.line.Load() {
		return 0, ""
	}
	return whisperVersion, base64.RawURLEncoding.EncodeToString(w.key.PublicKey().Bytes())
}

// enter makes the whisper key of a call and starts the clock of the whisper service.
func (w *WhisperCtl) enter(callID string) {
	k, err := whisper.NewWhisperKey()
	if err != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	w.mu.Lock()
	w.key, w.callID, w.enteredAt, w.stop = k, callID, w.c.now(), cancel
	w.frames = map[[8]byte]uint32{}
	w.mu.Unlock()
	w.line.Store(false)
	go w.run(ctx, callID)
}

// leave ends every whisper and destroys the key of the call.
func (w *WhisperCtl) leave() {
	w.mu.Lock()
	stop := w.stop
	w.key, w.callID, w.stop = nil, "", nil
	w.mu.Unlock()
	w.line.Store(false)
	if stop != nil {
		stop()
	}
	w.svc.Release()
	w.rcv.EndAll()
}

// run drives the service (20 ms) and the receiver (about 200 ms) and applies the room's switch.
func (w *WhisperCtl) run(ctx context.Context, callID string) {
	t := time.NewTicker(20 * time.Millisecond)
	defer t.Stop()
	n := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		w.svc.Tick()
		if n++; n%10 == 0 {
			w.rcv.Tick()
			w.revalidate(callID)
		}
	}
}

// revalidate asks again whether what is going on is still allowed: a whisper to this node ends when its
// whisperer is no longer admitted (blocked, muted by a moderator, the room's switch turned off), and a whisper of
// this node ends when the room's switch goes off or this member may no longer speak in the room (vwhisper.md §7).
func (w *WhisperCtl) revalidate(callID string) {
	for _, peer := range w.rcv.ActivePeers() {
		if !w.admit(peer) {
			w.rcv.EndFrom(peer)
		}
	}
	if w.svc.Active() && w.app.WhisperMayPress(callID) != nil {
		w.svc.Release()
	}
}

// Press starts a whisper to a member of the call, named by its call peer (a device ID in hex).
func (w *WhisperCtl) Press(ctx context.Context, peer string) error {
	raw, err := hex.DecodeString(peer)
	if err != nil || len(raw) != 32 {
		return whisper.ErrTarget
	}
	var device [32]byte
	copy(device[:], raw)
	callID := w.currentCall()
	if callID == "" {
		return ErrNoWhisper
	}
	if err := w.app.WhisperMayPress(callID); err != nil {
		return err // the room's switch is off, or this member may not speak here: nothing is touched
	}
	node, ok := w.host.NodeOfDevice(device)
	if !ok {
		return whisper.ErrTarget
	}
	wk, ok := w.app.WhisperKeyOf(callID, hex.EncodeToString(node[:]))
	if !ok {
		return whisper.ErrTarget // the target announced no whisper key: it cannot hear whispers
	}
	return w.svc.Press(ctx, device, wk)
}

// Release ends the whisper of this node, if one is going on.
func (w *WhisperCtl) Release() { w.svc.Release() }

// Active tells whether this node is whispering.
func (w *WhisperCtl) Active() bool { return w.svc.Active() }

// SetReceiveState tells the whisper what the screen knows: whether this node shares a screen with system
// sound and how that sound keeps the app's own audio out, and whether it is deafened. In any of the states
// that cannot keep a whisper out of the shared sound, or while deafened, whisper is not accepted and one that
// is playing ends (vwhisper.md §7.2, review N1 and item 8).
func (w *WhisperCtl) SetReceiveState(sharingSound bool, guard string, deafened bool) {
	w.mu.Lock()
	w.sound, w.guard, w.deaf = sharingSound, guard, deafened
	blocked := w.deaf || (w.sound && w.guard != "own-audio-excluded")
	w.mu.Unlock()
	if blocked {
		w.rcv.EndAll()
	}
}

var _ WhisperAnnouncer = (*WhisperCtl)(nil)
