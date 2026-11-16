package node

import (
	"context"

	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/call/whisper"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// The runtime's part of whisper (docs/protocol/v2/vwhisper.md §5.1): what the app asks of the node to decide
// whether a whisper may open a session, and to reach a call member by its device.

// WhisperPolicy is what decides whether a whisper may open a new session: the call route, whether the node
// is behind a proxy (Tor or a SOCKS5 proxy: it opens no direct socket), and whether it is anonymous.
func (r *Runtime) WhisperPolicy() whisper.Policy {
	return whisper.Policy{
		Route:     r.CallRoute(),
		Proxy:     r.egress != nil,
		Anonymous: r.cfg.Cards != nil && r.cfg.Cards.Visibility() == cards.Anonymous,
	}
}

// WhisperLink is the live session with a device, without dialing (the call layer's own view of links).
func (r *Runtime) WhisperLink(device [32]byte) (route.Link, bool) { return callLinks{r}.Link(device) }

// DialSession opens a session with a device through the node's own dial rules (the target's card is
// known: it is a member of the group). The dial is explicit: a person was named for this whisper.
func (r *Runtime) DialSession(ctx context.Context, device [32]byte) error {
	card := r.cardBook.Latest(device)
	if card == nil {
		return ErrNoPeerCard
	}
	_, _, err := r.established(ctx, DeviceID(device), DialOpt{Card: card, Explicit: true})
	return err
}

// NodeOfDevice is the account behind a device of a call member: the one the call/2 stream noted, or the
// account of the device's card.
func (r *Runtime) NodeOfDevice(device [32]byte) ([32]byte, bool) {
	if n, ok := r.callNodes.get(device); ok {
		return n, true
	}
	if card := r.cardBook.Latest(device); card != nil {
		return card.NodeID, true
	}
	return [32]byte{}, false
}
