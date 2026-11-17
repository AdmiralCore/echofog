package app

import (
	"context"
	"errors"
)

// Stage in a voice room (docs/protocol/v2/stage.md, MSG-STAGE-1 part 1). This file is the app's side: the events hand, give, take
// and stage of the registry, who is a host by this node's own copy of the group log, the roster of the call, and the judge the
// call layer asks about every unit.

// ErrNoStage reports a stage action that this node may not do now (not a host, no such call, the room's switch is off).
var ErrNoStage = errors.New("app: no stage")

// StageGate is what the app drives in the call layer: the judge of who may speak, the signed-only rule, and the gate of the
// local microphone. The call layer forgets all three when the call is left (stage.md §6.3, M6).
type StageGate interface {
	StageOn(callID string, judge func(device [32]byte) bool)
	StageOff(callID string)
	StageMute(callID string, muted bool)
}

// SetStageGate sets the call layer's side (nil: none).
func (a *App) SetStageGate(g StageGate) {}

// SetDeviceResolver sets how a call peer (a device) is mapped to the account behind it; without one a device equal to the node
// ID or the peer ID of a member of the group is that member's.
func (a *App) SetDeviceResolver(f func(device [32]byte) ([32]byte, bool)) {}

// StageView is what the screen shows of a stage.
type StageView struct {
	Mode     string // "open" or "stage"
	Epoch    uint32
	Speakers []string // call peers, base64url
	Hands    []string // call peers with a hand up (hosts only)
	Host     bool     // this node is a host
	Speaker  bool     // this node may speak
	Waiting  bool     // in stage with no roster yet
	Without  []string // accounts (hex) that cannot be on the stage: no sv, sk or key exchange (hosts only)
}

// StageInfo is the stage of a call this node knows.
func (a *App) StageInfo(group, room string) (StageView, bool) { return StageView{}, false }

// StageSetMode switches the stage on or off (a host).
func (a *App) StageSetMode(ctx context.Context, group, room, callID string, on bool) error {
	return ErrNoStage
}

// StageGive gives the word to a call peer (a host).
func (a *App) StageGive(ctx context.Context, group, room, callID, peer string) error {
	return ErrNoStage
}

// StageTake takes the word back (a host, or the speaker itself).
func (a *App) StageTake(ctx context.Context, group, room, callID, peer string) error {
	return ErrNoStage
}

// StageHand raises or lowers this node's hand (a listener).
func (a *App) StageHand(ctx context.Context, group, room, callID string, up bool) error {
	return ErrNoStage
}

// StageAllows is the judge: whether the unit of a broadcaster may be played now.
func (a *App) StageAllows(callID string, device [32]byte) bool { return true }
