package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/internal/services/call/door"
)

// Clips of a stream (MSG-REWIND-1b, docs/protocol/v2/rewind.md). The cut itself is the viewer's own and stays on
// the viewer's device; what goes to the room is one ephemeral event of the registry, "clip": somebody cut N seconds
// of a stream. It is the honest part (the room sees that a clip was made) and it carries the room's switch "clip":
// a moderator turns clips off for the room, and the viewer's node then refuses the export in the core (the gate
// the node puts on the call layer, App.RoomClipsAllowedFor), not only in the interface.

// ErrClipsOff reports a room that has turned clips off.
var ErrClipsOff = errors.New("app: clips are off in this room")

const (
	clipMaxStreamID = 64
	clipMaxSeconds  = 30
)

// ClipNote is what the screen is told: a clip of a stream was made, how many seconds long.
type ClipNote struct {
	Stream  string `json:"stream"`
	Seconds int    `json:"seconds"`
}

type clipWire struct {
	S string `json:"s"` // the stream's ID
	N int    `json:"n"` // seconds, 1..30
}

func decodeClip(w *callWire) (callPayload, bool) {
	if len(w.E) == 0 {
		return callPayload{}, false
	}
	var e clipWire
	if json.Unmarshal(w.E, &e) != nil || e.S == "" || len(e.S) > clipMaxStreamID || strings.ContainsAny(e.S, "\x00\n\r") ||
		e.N < 1 || e.N > clipMaxSeconds {
		return callPayload{}, false
	}
	return callPayload{Raw: w.E}, true
}

// registerClip adds the types of clips.
func registerClip(r *eventRegistry) {
	r.register(eventType{
		Kind: "clip", Screen: "callclip", Size: callEventMaxBytes, Burst: 1, Window: 5 * time.Second,
		Who: whoMember, Switch: "clip", NeverJournal: true, OffErr: ErrClipsOff, FastErr: ErrEventTooFast,
		Decode: decodeClip,
		Fill: func(ev *GroupEvent, p callPayload) {
			var e clipWire
			if json.Unmarshal(p.Raw, &e) == nil {
				ev.Clip = &ClipNote{Stream: e.S, Seconds: e.N}
			}
		},
	})
}

// SendRoomClipNote tells the room's call that this node cut a clip of a stream. It is refused when the room has
// clips off. The clip is not sent by this: it is a note, and the file goes the usual way.
func (a *App) SendRoomClipNote(ctx context.Context, group, room, callID, stream string, seconds int) error {
	if stream == "" || len(stream) > clipMaxStreamID || seconds < 1 || seconds > clipMaxSeconds {
		return ErrBadGroup
	}
	raw, err := json.Marshal(clipWire{S: stream, N: seconds})
	if err != nil {
		return ErrBadGroup
	}
	return a.sendCallEvent(ctx, a.registry().types["clip"], group, room, callID, callWire{E: raw})
}

// RoomClipsAllowed says whether the room allows clips: a switch that was never set is on.
func (a *App) RoomClipsAllowed(group, room string) bool {
	if room == "" {
		return true
	}
	if v, ok := a.RoomSwitches(group, room)["clip"]; ok {
		return v
	}
	return true
}

// RoomClipsAllowedFor says whether clips are allowed in the call the call layer knows by id. A call that is
// no group's or room's (a call of two, whose id is not in the book) has no room switch: clips are allowed.
func (a *App) RoomClipsAllowedFor(callLayerID string) bool {
	now := a.nowT()
	a.gc.mu.Lock()
	var group, room string
	for key, g := range a.gc.m {
		if g == nil || a.gc.live(key, now) == nil {
			continue
		}
		id := g.CallID
		if !door.ValidID(id) {
			id, _ = call.DeriveRoom(id)
		}
		if id == callLayerID {
			group, room, _ = splitKey(key)
			break
		}
	}
	a.gc.mu.Unlock()
	if group == "" {
		return true
	}
	return a.RoomClipsAllowed(group, room)
}
