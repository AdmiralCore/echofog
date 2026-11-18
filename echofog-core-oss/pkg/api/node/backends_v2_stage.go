package node

import (
	"context"
	"encoding/base64"
	"encoding/hex"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// The stage of a voice room's call for the screen (MSG-STAGE-1, docs/protocol/v2/stage.md; STAGE-UI-1).

// StageMemberDTO is a member the host's screen lists: an account (hex) and the devices it may be in the call with
// (call peers, hex: the form the screen's list of the call's members uses), so that the screen can name the one that is there.
type StageMemberDTO struct {
	Account string   `json:"account"`
	Devices []string `json:"devices,omitempty"`
}

// StageDTO is what the screen draws of a stage.
type StageDTO struct {
	Mode     string           `json:"mode"` // "open" or "stage"
	Epoch    uint32           `json:"epoch"`
	Speakers []string         `json:"speakers"`          // call peers (hex) named in the roster
	Hosts    []StageMemberDTO `json:"hosts,omitempty"`   // the hosts in the call, for every screen: a host speaks without being in the roster
	Hands    []StageMemberDTO `json:"hands,omitempty"`   // hosts only, first raised first
	Without  []StageMemberDTO `json:"without,omitempty"` // hosts only: cannot be on the stage
	Host     bool             `json:"host"`
	Speaker  bool             `json:"speaker"`
	Waiting  bool             `json:"waiting,omitempty"`
	Unsigned bool             `json:"unsigned,omitempty"`
}

type v2GroupStage interface {
	StageInfo(group, room string) (app.StageView, bool)
	StageSetMode(ctx context.Context, group, room, callID string, on bool) error
	StageGive(ctx context.Context, group, room, callID, peer string) error
	StageTake(ctx context.Context, group, room, callID, peer string) error
	StageHand(ctx context.Context, group, room, callID string, up bool) error
}

var _ v2GroupStage = (*app.App)(nil)

func (n *NodeApi) v2Stage() (v2GroupStage, error) {
	b, ok := n.backends.call.(*v2CallBackend)
	if !ok {
		return nil, errCallLayerOff
	}
	g, err := b.groupCalls()
	if err != nil {
		return nil, err
	}
	s, ok := g.(v2GroupStage)
	if !ok {
		return nil, errCallLayerOff
	}
	return s, nil
}

// stageDTO turns the app's view into the screen's: a call peer base64url becomes the hex a call member has, and an account gets
// the devices it can be in the call with.
func stageDTO(v app.StageView) *StageDTO {
	out := &StageDTO{Mode: v.Mode, Epoch: v.Epoch, Speakers: stageSpeakers(v.Speakers), Host: v.Host, Speaker: v.Speaker, Waiting: v.Waiting, Unsigned: v.Unsigned}
	member := func(acct string) StageMemberDTO { return StageMemberDTO{Account: acct, Devices: v.Devices[acct]} }
	for _, a := range v.Hosts {
		out.Hosts = append(out.Hosts, member(a))
	}
	for _, a := range v.Hands {
		out.Hands = append(out.Hands, member(a))
	}
	for _, a := range v.Without {
		out.Without = append(out.Without, member(a))
	}
	return out
}

// stageSpeakers are the roster's call peers in hex; a malformed one is left out.
func stageSpeakers(sp []string) []string {
	out := []string{}
	for _, p := range sp {
		if h := stagePeerHex(p); h != "" {
			out = append(out, h)
		}
	}
	return out
}

// stagePeerHex is a call peer (base64url, 32 bytes) in hex; "" when it is not one.
func stagePeerHex(p string) string {
	raw, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil || len(raw) != 32 {
		return ""
	}
	return hex.EncodeToString(raw)
}

// StageInfo is the stage of a voice room's call as this node knows it; nil when the call is not known.
func (n *NodeApi) StageInfo(groupID, room string) (*StageDTO, error) {
	s, err := n.v2Stage()
	if err != nil {
		return nil, err
	}
	v, ok := s.StageInfo(groupID, room)
	if !ok {
		return nil, nil
	}
	return stageDTO(v), nil
}

// StageSetMode starts or ends the stage (a host).
func (n *NodeApi) StageSetMode(groupID, room, callID string, on bool) error {
	s, err := n.v2Stage()
	if err != nil {
		return err
	}
	ctx, cancel := v2Ctx()
	defer cancel()
	return v2Err(s.StageSetMode(ctx, groupID, room, callID, on))
}

// StageGive gives the word to a call peer (hex, as the screen knows it) (a host).
func (n *NodeApi) StageGive(groupID, room, callID, peer string) error {
	return n.stageGiveTake(groupID, room, callID, peer, true)
}

// StageTake takes the word back from a call peer (hex) (a host).
func (n *NodeApi) StageTake(groupID, room, callID, peer string) error {
	return n.stageGiveTake(groupID, room, callID, peer, false)
}

func (n *NodeApi) stageGiveTake(groupID, room, callID, peer string, give bool) error {
	s, err := n.v2Stage()
	if err != nil {
		return err
	}
	raw, derr := hex.DecodeString(peer)
	if derr != nil || len(raw) != 32 {
		return v2Err(app.ErrNoStage)
	}
	p := base64.RawURLEncoding.EncodeToString(raw)
	ctx, cancel := v2Ctx()
	defer cancel()
	if give {
		return v2Err(s.StageGive(ctx, groupID, room, callID, p))
	}
	return v2Err(s.StageTake(ctx, groupID, room, callID, p))
}

// StageHand raises or lowers this node's hand (a listener).
func (n *NodeApi) StageHand(groupID, room, callID string, up bool) error {
	s, err := n.v2Stage()
	if err != nil {
		return err
	}
	ctx, cancel := v2Ctx()
	defer cancel()
	return v2Err(s.StageHand(ctx, groupID, room, callID, up))
}

// stageEventKind says whether a group event kind belongs to the stage.
func stageEventKind(k string) bool { return k == "callstage" || k == "callhand" || k == "callyou" }

// stageGroupEvent is the part of a stage event the screen reads, in the screen's forms.
func stageGroupEvent(ev app.GroupEvent) GroupEvent {
	return GroupEvent{Kind: ev.Kind, GroupID: ev.Group, Room: ev.Room, CallID: ev.CallID, From: ev.From, Phase: ev.Phase, Mode: ev.Mode, Epoch: ev.Epoch, Speakers: stageSpeakers(ev.Speakers), Up: ev.Up}
}
