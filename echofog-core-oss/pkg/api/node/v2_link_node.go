package node

import (
	"context"
	"log/slog"

	"github.com/echofog/echofog-core/pkg/api/v2api"
	"github.com/echofog/echofog-core/pkg/events"
)

// linkTopic is the event bus topic of the connection state.
const linkTopic = "v2:link"

// LinkStateEvent is one change of the connection state, as the window gets it. State is "offline",
// "no-entry", "connecting" or "connected"; Reason is a failure class, never an address.
type LinkStateEvent struct {
	State    string `json:"state"`
	Reason   string `json:"reason"`
	Sessions int    `json:"sessions"`
}

func (n *NodeApi) emitLinkState(st v2LinkStatus) {
	n.emit(linkTopic, LinkStateEvent{State: string(st.State), Reason: st.Reason, Sessions: st.Sessions})
}

// OnLinkState calls cb on every change of the connection state. It returns the cancel. Events may
// arrive out of order: take one as the signal to read GetNetworkStats.
func (n *NodeApi) OnLinkState(cb func(LinkStateEvent)) func() {
	if n.node == nil || n.node.EventBus == nil {
		return func() {}
	}
	return n.node.EventBus.On(linkTopic, func(ev events.Event) {
		if e, ok := ev.Payload.(LinkStateEvent); ok {
			cb(e)
		}
	})
}

// startKeeper attaches the keeper to the running stack. It is called once, after the app layer
// started and the entry list was offered.
func (s *v2Stack) startKeeper(ctx context.Context, log *slog.Logger, onChange func(v2LinkStatus)) {
	if s == nil || s.rt == nil {
		return
	}
	s.keep = v2api.NewKeeper(s.entry().KeeperConfig(log, onChange))
	s.keep.Start(ctx)
}
