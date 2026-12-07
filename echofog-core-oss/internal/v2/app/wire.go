package app

import (
	"context"
	"encoding/hex"
	"errors"
	"sort"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// Receiver is the receiving side of the conversation engine (*convsync.Engine).
type Receiver interface {
	Receive(ctx context.Context, from [32]byte, pm *chatpb.PersonalMessageProto) bool
}

// Taker is a Receiver that also tells when what it took could not be written down.
type Taker interface {
	Take(ctx context.Context, from [32]byte, pm *chatpb.PersonalMessageProto) (bool, error)
}

// OnIncoming takes every message chat/2 delivers from an authenticated account and gives it to the
// part that owns it: a file offer or a voice message to the files, a log event or a sync message to the
// conversation engine, a join request to the groups. It reports whether the message was one of these,
// so that nothing is shown twice; every refusal is silence.
//
// A blocked contact is heard in nothing that is its own with us: its direct messages, files, voice
// messages, join requests and syncs are dropped. The log of a group is shared with the others, so its
// events are taken from a blocked member as from anybody (dropping them would only make the logs differ);
// what the member may do in the group is the group's business.
func (a *App) OnIncoming(ctx context.Context, from [32]byte, pm *chatpb.PersonalMessageProto) bool {
	taken, _ := a.TakeIncoming(ctx, from, pm)
	return taken
}

// TakeIncoming is OnIncoming that also tells when the message could not be written down
// (convlog.ErrStore): it must not be acknowledged, so that it comes again. Every refusal is final.
func (a *App) TakeIncoming(ctx context.Context, from [32]byte, pm *chatpb.PersonalMessageProto) (bool, error) {
	if pm == nil {
		return false, nil
	}
	if isOwnWire(pm) {
		return true, nil // taken only from our own account with the device named (TakeFromOwnDevice); never from anybody else
	}
	if s := pm.GetCall(); s != nil {
		// a call signal that came without the time of its relay: it can be a missed call only
		a.OnCallSignal(from, s, time.Time{})
		return true, nil
	}
	blocked := a.blockedNode(from)
	if p := pm.GetProfile(); p != nil {
		if !blocked {
			a.takeProfile(from, p)
			a.sendProfile(hex.EncodeToString(from[:]))
		}
		return true, nil
	}
	if !blocked {
		defer a.sendProfile(hex.EncodeToString(from[:])) // a contact that writes gets the profile
	}
	switch pm.GetType() {
	case chatpb.PersonalMessageType_MSG_TYPE_FILE:
		if !blocked {
			if err := a.OnFileOffer(from, pm); errors.Is(err, convlog.ErrStore) {
				return true, err
			}
		}
		return true, nil
	case chatpb.PersonalMessageType_MSG_TYPE_VOICE:
		if !blocked {
			if _, err := a.OnVoice(from, pm); errors.Is(err, convlog.ErrStore) {
				return true, err
			}
		}
		return true, nil
	}
	if a.isCallWire(pm) {
		return a.OnGroupCall(ctx, from, pm), nil
	}
	if blocked {
		switch raw := pm.GetConvEvent(); {
		case len(pm.GetConvSync()) > 0:
			return true, nil
		case len(raw) > 0:
			if cid, ok := convlog.PeekConv(raw); !ok || !a.isGroupConv(cid) {
				return true, nil
			}
		default:
			return a.isJoin(pm), nil // a join request is the blocked contact's own business with us
		}
	}
	var fresh *convlog.Conv // the direct chat of a request this message may begin
	if !blocked {
		// who may write, and the bounds of message requests (gate.go)
		if pm, fresh = a.admit(ctx, from, pm); pm == nil {
			return true, nil
		}
		a.noteCarrier(from, pm) // before it shows: it may be read at once
	}
	node := ""
	if fresh != nil {
		node = hex.EncodeToString(from[:])
		a.holdRequest(node)
	}
	var taken bool
	var err error
	switch r := a.cfg.Convs.(type) {
	case Taker:
		taken, err = r.Take(ctx, from, pm)
	case Receiver:
		taken = r.Receive(ctx, from, pm)
	}
	if fresh != nil {
		a.settleRequest(node, *fresh)
		a.trimRequests()
	}
	if taken {
		if err == nil && !blocked && fresh == nil {
			a.passToOwn(ctx, from, pm)
		}
		return true, err
	}
	return a.OnGroupMessage(ctx, from, pm), nil
}

// passToOwn gives the other devices what a contact wrote to this one in the direct chat. A message request waits where it
// came.
func (a *App) passToOwn(ctx context.Context, from [32]byte, pm *chatpb.PersonalMessageProto) {
	m, ok := a.cfg.Convs.(interface {
		CopyIncoming(context.Context, [32]byte, []byte)
	})
	if ok && len(pm.GetConvEvent()) > 0 && a.contactOK(from) == nil {
		m.CopyIncoming(ctx, from, pm.GetConvEvent())
	}
}

func (a *App) isJoin(pm *chatpb.PersonalMessageProto) bool {
	return len(pm.GetMetadata()) >= len(joinPrefix) && pm.GetMetadata()[:len(joinPrefix)] == joinPrefix
}

func (a *App) isGroupConv(cid convlog.ConvID) bool {
	if a.cfg.Groups == nil {
		return false
	}
	_, ok := a.cfg.Groups.Conv(cid)
	return ok
}

// blockedNode reports whether node is a contact that is blocked.
func (a *App) blockedNode(node [32]byte) bool {
	return a.contactOK(node) == ErrBlocked
}

// groupOfSender names the group a file offer from node is taken in: "" for a contact (a direct offer),
// otherwise a group this node and the sender are both in, found in this node's own roster. The sender
// never names it (the offer has no such field), so it cannot claim a group it is not in. Nobody known
// gives "", which OnFileOffer refuses.
func (a *App) groupOfSender(ctx context.Context, node [32]byte) string {
	if a.contactOK(node) == nil {
		return ""
	}
	if a.cfg.Groups == nil || a.cfg.PubOf == nil {
		return ""
	}
	pub, err := a.cfg.PubOf(ctx, node)
	if err != nil {
		return ""
	}
	shared := a.cfg.Groups.SharedGroups(pub)
	if len(shared) == 0 {
		return ""
	}
	ids := make([]string, 0, len(shared))
	for _, c := range shared {
		ids = append(ids, c.Group)
	}
	sort.Strings(ids)
	return ids[0]
}

// ChatEvents is what the runtime hands to chat.ServiceConfig.Events: messages go to OnIncoming, the
// status of an own message to the tracker st (it may be nil), knocks and their answers to OnControl.
func (a *App) ChatEvents(st *ChatStates) chat.Events {
	a.WatchLinks()
	return chat.Events{
		Message: func(in chat.Incoming) error {
			if own, err := a.TakeFromOwnDevice(context.Background(), in); own {
				return err
			}
			_, err := a.TakeIncoming(context.Background(), in.From, in.Message)
			return err
		},
		Status: func(id [16]byte, s chat.State) {
			if st != nil {
				st.OnStatus(id, s)
			}
		},
		Control: a.OnControl,
		Renewed: a.SessionRenewed,
	}
}

// NodeOfPeer turns the peer id a message names its author by (the v1 id of the account key) into the
// node ID the contacts and the members are known by. It knows the accounts the engine has met, the keys
// saved from earlier runs and the keys the groups' logs name; nobody else.
func (a *App) NodeOfPeer(peer string) (string, bool) {
	raw, err := hex.DecodeString(peer)
	if err != nil || len(raw) != 32 {
		return "", false
	}
	p := types.PeerID(raw)
	cv, err := a.convs()
	if err != nil {
		return "", false
	}
	if p == cv.Log().Self() {
		return hex.EncodeToString(a.cfg.Self[:]), true
	}
	pub, ok := cv.PubOfPeer(p)
	if !ok {
		pub, ok = a.savedPub(p)
	}
	if !ok && a.cfg.Groups != nil {
		pub, ok = a.cfg.Groups.pubOfPeer(p)
	}
	if !ok {
		return "", false
	}
	n := convsync.NodeOf(pub)
	return hex.EncodeToString(n[:]), true
}
