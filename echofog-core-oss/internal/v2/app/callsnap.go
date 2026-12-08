package app

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/internal/services/call/door"
)

// Photo booth (MSG-BOOTH-1, docs/protocol/v2/photobooth.md). The picture is the member's own and never leaves
// the device; what goes to the room is one ephemeral event of the registry, "snap": somebody took a snapshot of N
// tiles. It carries the room's switch "snap": a moderator turns the booth off, and the node then refuses the
// request in the core (BoothSnap in pkg/api/node asks RoomSnapsAllowed), not only on the screen.

// ErrSnapsOff reports a room that has turned the photo booth off.
var ErrSnapsOff = errors.New("app: the photo booth is off in this room")

// SnapMaxTiles is the most tiles one snapshot may name.
const SnapMaxTiles = 36

// snapEventMaxBytes is the size of a "snap" message: the payload is one small integer.
const snapEventMaxBytes = 512

// SnapNote is what the screen is told: somebody took a snapshot of this many tiles.
type SnapNote struct {
	Tiles int `json:"tiles"`
}

type snapWire struct {
	N int `json:"n"` // the number of tiles, 1..36
}

func decodeSnap(w *callWire) (callPayload, bool) {
	if len(w.E) == 0 {
		return callPayload{}, false
	}
	var e snapWire
	if json.Unmarshal(w.E, &e) != nil || e.N < 1 || e.N > SnapMaxTiles {
		return callPayload{}, false
	}
	return callPayload{Raw: w.E}, true
}

// registerSnap adds the types of snapshots.
func registerSnap(r *eventRegistry) {
	r.register(eventType{
		Kind: "snap", Screen: "callsnap", Size: snapEventMaxBytes, Burst: 1, Window: 10 * time.Second,
		Who: whoMember, Switch: "snap", NeverJournal: true, OffErr: ErrSnapsOff, FastErr: ErrEventTooFast,
		Decode: decodeSnap,
		Fill: func(ev *GroupEvent, p callPayload) {
			var e snapWire
			if json.Unmarshal(p.Raw, &e) == nil {
				ev.Snap = &SnapNote{Tiles: e.N}
			}
		},
	})
}

// SendRoomSnapNote tells the room's call that this node took a snapshot of tiles tiles. It is refused when the
// room has the booth off, and when this node took one less than ten seconds ago (the sender's own rate).
func (a *App) SendRoomSnapNote(ctx context.Context, group, room, callID string, tiles int) error {
	if tiles < 1 || tiles > SnapMaxTiles {
		return ErrBadGroup
	}
	raw, err := json.Marshal(snapWire{N: tiles})
	if err != nil {
		return ErrBadGroup
	}
	return a.sendCallEvent(ctx, a.registry().types["snap"], group, room, callID, callWire{E: raw})
}

// RoomSnapsAllowed says whether the room allows the photo booth: a switch that was never set is on.
func (a *App) RoomSnapsAllowed(group, room string) bool {
	if room == "" {
		return true
	}
	if v, ok := a.RoomSwitches(group, room)["snap"]; ok {
		return v
	}
	return true
}

// RoomSnapsAllowedFor says whether the booth is allowed in the call the call layer knows by id. A call that is
// no group's or room's has no room switch: the booth is allowed.
func (a *App) RoomSnapsAllowedFor(callLayerID string) bool {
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
	return a.RoomSnapsAllowed(group, room)
}
