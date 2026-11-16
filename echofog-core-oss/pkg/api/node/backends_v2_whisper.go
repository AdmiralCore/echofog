package node

import (
	"context"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// Whisper in a voice room (MSG-VWHISPER-1, docs/protocol/v2/vwhisper.md): the facade of the press on an avatar.

var _ app.WhisperHost = (*node.Runtime)(nil)

// v2Whisperer is the part of *app.Calls the whisper API uses.
type v2Whisperer interface {
	Whisper() *app.WhisperCtl
}

func (n *NodeApi) v2WhisperCtl() (*app.WhisperCtl, error) {
	b, ok := n.backends.call.(*v2CallBackend)
	if !ok {
		return nil, errCallLayerOff
	}
	w, ok := b.calls.(v2Whisperer)
	if !ok {
		return nil, errCallLayerOff
	}
	ctl := w.Whisper()
	if ctl == nil {
		return nil, app.ErrNoWhisper
	}
	return ctl, nil
}

// StartWhisper starts a whisper to a member of the call, named by its call peer (a device ID in hex). It
// returns once the whisper is going (the room's microphone is silent from then on) or when it cannot start
// (nothing was sent and the microphone was not touched).
func (n *NodeApi) StartWhisper(peer string) error {
	ctl, err := n.v2WhisperCtl()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return v2Err(ctl.Press(ctx, peer))
}

// StopWhisper ends the whisper of this node: the room's microphone returns.
func (n *NodeApi) StopWhisper() error {
	ctl, err := n.v2WhisperCtl()
	if err != nil {
		return err
	}
	ctl.Release()
	return nil
}

// SetWhisperLine tells the core that the page negotiated the whisper line of the bridge: until it does, this node
// announces no whisper (an old page that does not know the line never says so).
func (n *NodeApi) SetWhisperLine(ok bool) {
	if ctl, err := n.v2WhisperCtl(); err == nil {
		ctl.SetLine(ok)
	}
}

// WhisperActive says whether this node is whispering now (the core ends a whisper by itself: the 60 s limit, the
// target left).
func (n *NodeApi) WhisperActive() bool {
	ctl, err := n.v2WhisperCtl()
	return err == nil && ctl.Active()
}

// WhisperAvailable says whether whisper works on this node in this build.
func (n *NodeApi) WhisperAvailable() bool {
	ctl, err := n.v2WhisperCtl()
	return err == nil && ctl != nil
}

// SetWhisperReceiveState tells the core whether this node shares a screen with system sound, how that sound
// keeps the app's own audio out ("own-audio-excluded", "echo-cancel" or "none"), and whether it is deafened:
// whisper is not accepted in a state that cannot keep it out of the shared sound.
func (n *NodeApi) SetWhisperReceiveState(sharingSound bool, guard string, deafened bool) {
	if ctl, err := n.v2WhisperCtl(); err == nil {
		ctl.SetReceiveState(sharingSound, guard, deafened)
	}
}
