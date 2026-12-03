package node

import (
	"github.com/echofog/echofog-core/pkg/api/v2api"
	"github.com/echofog/echofog-core/pkg/dto"
	coreNode "github.com/echofog/echofog-core/pkg/node"
	"sync"
)

// What of the protocol 2 message backend belongs to the desktop facade: the subscriptions made before the app layer
// is attached, the attach itself, and the ring decision's reading of the privacy settings (E19-2c-2).

type IncomingCall = v2api.IncomingCall

type v2Messenger = v2api.Messenger

var (
	_ chatBackend  = (*v2api.MsgBackend)(nil)
	_ groupBackend = (*v2api.MsgBackend)(nil)
	_ fileBackend  = (*v2api.MsgBackend)(nil)
)

// v2Subs remembers what the UI subscribed to before the v2 layer was attached: the desktop
// subscribes once at start-up, and the app layer may come later. AttachV2Messenger replays them.
type v2Subs struct {
	mu    sync.Mutex
	conv  func(ConvChange)
	group func(GroupEvent)
	file  func(dto.FileTransferDTO)
	state func(MessageStateDTO)
	ring  func(IncomingCall)
	b     *v2api.MsgBackend // set once attached
}

func (s *v2Subs) rememberConv(cb func(ConvChange)) {
	s.mu.Lock()
	s.conv = cb
	s.mu.Unlock()
}

func (s *v2Subs) rememberGroup(cb func(GroupEvent)) {
	s.mu.Lock()
	s.group = cb
	s.mu.Unlock()
}

func (s *v2Subs) rememberFile(cb func(dto.FileTransferDTO)) {
	s.mu.Lock()
	s.file = cb
	s.mu.Unlock()
}

func (s *v2Subs) rememberState(cb func(MessageStateDTO)) {
	s.mu.Lock()
	s.state = cb
	s.mu.Unlock()
}

// AttachV2Messenger gives the facade the v2 chat, group and file layer: those three domains answer
// from it from now on, and what the UI subscribed to before is subscribed again. At protocol 1 it does
// nothing. Call it once, after AttachV2.
func (n *NodeApi) AttachV2Messenger(m v2Messenger) {
	if m == nil || n.node == nil || n.node.Cfg == nil || !n.node.Cfg.IsV2() {
		return
	}
	b := v2api.NewMsgBackend(m)
	n.backends.chat, n.backends.group, n.backends.file = b, b, b
	n.v2m.mu.Lock()
	n.v2m.b = b
	conv, group, file, ring, state := n.v2m.conv, n.v2m.group, n.v2m.file, n.v2m.ring, n.v2m.state
	n.v2m.mu.Unlock()
	if conv != nil {
		b.SubscribeConversations(conv)
	}
	if group != nil {
		b.SubscribeGroupEvents(group)
	}
	if file != nil {
		b.OnFileTransfer(file)
	}
	if ring != nil {
		b.WatchCalls(ring, n.callsWho)
	}
	if state != nil {
		b.OnMessageState(state)
	}
}

// OnIncomingCall calls cb for every call invitation that arrives in a direct chat: a ringing one, or a
// missed one (it waited in a relay's mailbox). A later subscription replaces the earlier one, nil
// stops it. At protocol 1 it stays silent: there the invitation comes through MessageHandler.
//
// At protocol 2 the invitation is a chat message (InviteToCall) and arrives as a change of its chat;
// MessageHandler is closed. Who may ring is the v1 rule: a blocked contact never, a stranger only when
// the user lets everyone call, and nobody when the user lets nobody.
func (n *NodeApi) OnIncomingCall(cb func(IncomingCall)) {
	n.v2m.mu.Lock()
	n.v2m.ring = cb
	b := n.v2m.b
	n.v2m.mu.Unlock()
	if b != nil {
		b.WatchCalls(cb, n.callsWho)
	}
}

// callsWho is the user's choice of who may call.
func (n *NodeApi) callsWho() string {
	if n.node == nil {
		return coreNode.DefaultPrivacy.Calls
	}
	return n.node.GetPrivacy().Calls
}
