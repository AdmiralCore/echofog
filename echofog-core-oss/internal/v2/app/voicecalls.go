package app

import (
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// NewCallVoiceRooms is who is in the voice rooms as the calls of the rooms tell it: the members of a
// room's call are the accounts that announced it ("call", "alive") and did not "leave"
// (call-events.md §2). The announcements already go to the group's members, so nothing more is sent.
// For a room with a door this is presence for display only, not who is let in (services.md §9.4).
//
// It does not know what a member shows: no announcement says whether a microphone, a camera or a
// stream is on, so Muted, Camera and Stream stay false. app gives the app once it runs (nil before).
func NewCallVoiceRooms(app func() *App) VoiceRooms { return callRooms{app} }

type callRooms struct{ app func() *App }

func (r callRooms) Roster(group, channel string) []VoiceMember {
	a := r.app()
	if a == nil {
		return nil
	}
	return a.inRoomCall(group, channel)
}

// inRoomCall lists who is in the call of a voice room now, by node ID. A member that has not announced
// itself for as long as a call lives unannounced is not listed, though others keep the call going: its
// "leave" may never come.
func (a *App) inRoomCall(group, room string) []VoiceMember {
	_, cv, c, _, err := a.grp(group)
	if err != nil || a.cfg.Groups == nil || room == "" {
		return nil
	}
	now := a.nowT()
	heard := map[string]bool{}
	a.gc.mu.Lock()
	if g := a.gc.live(callKey(group, room), now); g != nil {
		for node, at := range g.in {
			if now.Sub(time.Unix(at, 0)) <= callAliveFor {
				heard[node] = true
			}
		}
	}
	a.gc.mu.Unlock()
	if len(heard) == 0 {
		return nil
	}
	// the right is read again now: somebody removed or denied since is not listed, whatever they announced
	l := cv.Log()
	var out []VoiceMember
	for _, pub := range a.cfg.Groups.Members(c) {
		n := convsync.NodeOf(pub)
		node := hex.EncodeToString(n[:])
		peer := types.PeerPubKeyToID(types.PeerPublicKey(pub))
		if heard[node] && l.Participant(c, peer) && l.RightsIn(c, peer, room).Voice {
			out = append(out, VoiceMember{Node: node})
		}
	}
	slices.SortFunc(out, func(x, y VoiceMember) int { return strings.Compare(x.Node, y.Node) })
	return out
}
