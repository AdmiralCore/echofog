package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/ratelimit"
	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/internal/v2/keys"
)

// What the devices of one account tell each other (MULTIDEVICE-SPEC-1 step 4, docs/protocol/v2/sync.md): copies of what
// this account wrote in a direct chat (convsync.OwnCopyPrefix), and sync/1: how far a chat was read, its silence and
// notification rule, and that a call was answered here. All of it is a wire of chat/2 from the account to itself, sealed
// for one device; it is heard only from a device of the account's own signed list, and is never shown as a message.

// syncPrefix opens the metadata of a sync/1 word.
const syncPrefix = "fogsync1:"

const (
	// readEvery is the pause between two words about the same chat being read: a scroll marks many messages.
	readEvery = time.Second
	// syncLife is how long a word is tried; a call that was answered is no news after a moment.
	syncLife     = 24 * time.Hour
	syncCallLife = 30 * time.Second
	// maxSyncBytes bounds one word, maxReadChats the chats whose last word is kept for the pause.
	maxSyncBytes = 1024
	maxReadChats = 256
)

type syncMsg struct {
	K     string `json:"k"` // "read", "mute", "rule", "call", "ring" or "hist"
	Kind  string `json:"t,omitempty"`
	ID    string `json:"i,omitempty"`
	Ch    string `json:"c,omitempty"`
	Event string `json:"e,omitempty"`
	Until int64  `json:"u,omitempty"`
	Mode  string `json:"m,omitempty"`
	Call  string `json:"call,omitempty"`
	// hist: the position reached, and the highest number held of each author key
	Cursor string            `json:"a,omitempty"`
	Have   map[string]uint64 `json:"v,omitempty"`
}

// ownSender writes to the other devices of this account (*chat.Service does).
type ownSender interface {
	SendOwn(m *chatpb.PersonalMessageProto, life time.Duration) int
}

// ownTaker takes a copy of an outgoing message (*convsync.Engine does).
type ownTaker interface {
	TakeOwn(ctx context.Context, pm *chatpb.PersonalMessageProto) (bool, error)
}

type ownSync struct {
	mu    sync.Mutex
	reads map[ChatRef]*readSync
	in    *ratelimit.Keyed[[32]byte] // what a device says, by device
}

type readSync struct {
	last  time.Time
	want  string // the event waiting for the pause to end
	pos   uint64 // the Lamport time of the furthest one marked: an older mark after it says nothing
	armed bool
}

func (a *App) sayOwn(m syncMsg, life time.Duration) {
	s, ok := a.cfg.Chat.(ownSender)
	if !ok {
		return
	}
	raw, err := json.Marshal(m)
	if err != nil || len(raw) > maxSyncBytes {
		return
	}
	s.SendOwn(&chatpb.PersonalMessageProto{Metadata: syncPrefix + string(raw)}, life)
}

func (a *App) sayChat(k string, ref ChatRef, m syncMsg) {
	m.K, m.Kind, m.ID, m.Ch = k, ref.Kind, ref.ID, ref.Channel
	a.sayOwn(m, syncLife)
}

// sayRead tells the other devices how far ref was read: at once, or after readEvery with the latest position.
func (a *App) sayRead(ref ChatRef, event string, pos uint64) {
	if _, ok := a.cfg.Chat.(ownSender); !ok {
		return
	}
	now := a.cfg.Clock.Now()
	a.own.mu.Lock()
	if a.own.reads == nil || len(a.own.reads) >= maxReadChats && a.own.reads[ref] == nil {
		a.own.reads = map[ChatRef]*readSync{}
	}
	r := a.own.reads[ref]
	if r == nil {
		r = &readSync{}
		a.own.reads[ref] = r
	}
	if pos < r.pos {
		a.own.mu.Unlock()
		return
	}
	r.pos = pos
	if wait := r.last.Add(readEvery).Sub(now); wait > 0 {
		r.want = event
		arm := !r.armed
		r.armed = true
		a.own.mu.Unlock()
		if arm {
			a.readAfter(wait, func() { a.flushRead(ref, r) })
		}
		return
	}
	r.last = now
	a.own.mu.Unlock()
	a.sayChat("read", ref, syncMsg{Event: event})
}

func (a *App) flushRead(ref ChatRef, r *readSync) {
	a.own.mu.Lock()
	event := r.want
	r.want, r.armed, r.last = "", false, a.cfg.Clock.Now()
	a.own.mu.Unlock()
	if event != "" {
		a.sayChat("read", ref, syncMsg{Event: event})
	}
}

// ownDevice says whether device is another device of the account's signed list.
func (a *App) ownDevice(device [32]byte) bool {
	rt, ok := a.cfg.Runtime.(deviceLister)
	if !ok {
		return false
	}
	for _, d := range rt.AccountDevices() {
		if k, err := keys.Parse(d.Key); err == nil && !d.This && k.ID() == device {
			return true
		}
	}
	return false
}

// takeOwn takes what another device of this account says. An error only for a copy that could not be written down or
// is over the rate: it is to come again. Everything else that does not fit is dropped.
func (a *App) takeOwn(ctx context.Context, device [32]byte, pm *chatpb.PersonalMessageProto) error {
	if !a.ownDevice(device) {
		return nil
	}
	if strings.HasPrefix(pm.GetMetadata(), convsync.OwnCopyPrefix) {
		if t, ok := a.cfg.Convs.(ownTaker); ok {
			if _, err := t.TakeOwn(ctx, pm); errors.Is(err, convlog.ErrStore) || errors.Is(err, convsync.ErrBusy) {
				return err
			}
		}
		return nil
	}
	if strings.HasPrefix(pm.GetMetadata(), histBatchPrefix) {
		return a.histTake(ctx, device, pm) // a rate of its own: only what was asked for is taken
	}
	body, ok := strings.CutPrefix(pm.GetMetadata(), syncPrefix)
	if !ok || len(body) > maxHistWord {
		return nil
	}
	var m syncMsg
	if json.Unmarshal([]byte(body), &m) != nil {
		return nil
	}
	if m.K == "hist" {
		a.histServe(ctx, device, m) // its own rate: a long pull must not drown the words
		return nil
	}
	if len(body) > maxSyncBytes {
		return nil
	}
	a.own.mu.Lock()
	if a.own.in == nil {
		a.own.in = ratelimit.NewKeyed[[32]byte](10, 40, 16)
	}
	limit := a.own.in
	a.own.mu.Unlock()
	if !limit.AllowAt(device, 1, a.cfg.Clock.Now()) {
		return nil
	}
	a.applySync(ctx, m)
	return nil
}

// applySync does what a word says, without saying it again.
func (a *App) applySync(ctx context.Context, m syncMsg) {
	ref := ChatRef{Kind: m.Kind, ID: m.ID, Channel: m.Ch}
	switch m.K {
	case "read":
		c, err := a.resolve(ctx, ref, false)
		if err != nil {
			return
		}
		eid, err := requireEvent(m.Event)
		if err != nil {
			return
		}
		if cv, err := a.convs(); err == nil {
			_ = cv.Log().MarkReadIn(c, ref.Channel, eid) // a message not here yet is read when it comes and is read again
		}
	case "mute":
		if a.muteUntil(ref, m.Until) == nil {
			a.tellPrefs(ctx, ref)
		}
	case "rule":
		if a.setNotify(ref, m.Mode) == nil {
			a.tellPrefs(ctx, ref)
		}
	case "call":
		if a.ring != nil && len(m.Call) > 0 && len(m.Call) <= 128 {
			a.ring.Elsewhere(m.Call)
		}
	case "ring":
		// the invitation another device got: ID the caller, Event the coordinator, Until when it was stored
		from, ok := nodeBytes(m.ID)
		if a.ring != nil && ok && chatpb.ValidCallID(m.Call) && len(m.Event) == 64 && m.Until > 0 {
			a.ring.Forwarded(from, m.Call, m.Event, time.Unix(m.Until, 0))
		}
	}
}

// tellPrefs tells the window that the choices of ref changed without it.
func (a *App) tellPrefs(ctx context.Context, ref ChatRef) {
	c, err := a.resolve(ctx, ref, false)
	if err != nil {
		return
	}
	cv, err := a.convs()
	if err != nil {
		return
	}
	meta, ok := cv.Log().Meta(c)
	if !ok {
		return
	}
	if e, ok := a.entry(c, meta); ok && !e.hidden {
		a.publishChat(ConvChange{Ref: ref, Conversation: e, Prefs: true})
	}
}

// isOwnWire says whether pm is what the devices of one account tell each other.
func isOwnWire(pm *chatpb.PersonalMessageProto) bool {
	md := pm.GetMetadata()
	return strings.HasPrefix(md, syncPrefix) || strings.HasPrefix(md, histBatchPrefix) || strings.HasPrefix(md, convsync.OwnCopyPrefix)
}

// TakeFromOwnDevice takes a copy or a word that another device of this account wrote, and reports whether the letter was
// one: every path that hands incoming letters to the app asks it first. An error: the letter is to come again.
func (a *App) TakeFromOwnDevice(ctx context.Context, in chat.Incoming) (bool, error) {
	if !a.ownNode(in.From) || !isOwnWire(in.Message) {
		return false, nil
	}
	return true, a.takeOwn(ctx, in.Device, in.Message)
}

// ownNode reports whether node is this account's own.
func (a *App) ownNode(node [32]byte) bool { return node == a.cfg.Self && a.cfg.Self != [32]byte{} }

// sayRinging passes an invitation on to the other devices: a caller with an old device list reaches one of them.
func (a *App) sayRinging(from [32]byte, callID, coordinator string, stored time.Time) {
	a.sayOwn(syncMsg{K: "ring", ID: hex.EncodeToString(from[:]), Call: callID, Event: coordinator, Until: stored.Unix()}, syncCallLife)
}

// sayAnswered tells the other devices that the call was answered or refused here.
func (a *App) sayAnswered(callID string) { a.sayOwn(syncMsg{K: "call", Call: callID}, syncCallLife) }
