package convsync

import (
	"context"
	"encoding/hex"
	"log/slog"

	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"google.golang.org/protobuf/encoding/protowire"
)

// The fields of PersonalMessageProto a message of the log uses, and the length of the id chat/2
// writes into it (its 16 bytes in hex).
const (
	fieldID        = 1
	fieldConvEvent = 9
	fieldConvSync  = 10
	messageIDText  = 2 * chatpb.MessageID
)

// carried says whether chat/2 takes a message of the log whose body in the given field is n bytes
// long: it must fit a bucket together with what the message holds around it.
func carried(field protowire.Number) func(n int) bool {
	return func(n int) bool {
		return chatpb.Fits(protowire.SizeTag(fieldID) + protowire.SizeBytes(messageIDText) +
			protowire.SizeTag(field) + protowire.SizeBytes(n))
	}
}

// send sends a message of the log; one the transport does not take is written to the journal.
func (e *Engine) send(ctx context.Context, node [32]byte, pm *chatpb.PersonalMessageProto) error {
	var err error
	if short, ok := e.cfg.Net.(SpaceNet); ok && e.live(node) && e.ofSpace(pm) {
		err = short.SendSpace(ctx, node, pm)
	} else {
		err = e.cfg.Net.Send(ctx, node, pm)
	}
	if err != nil {
		LogUnsent(node, pm, err)
	}
	return err
}

// ofSpace says whether pm is an event or a comparison of one group.
func (e *Engine) ofSpace(pm *chatpb.PersonalMessageProto) bool {
	if e.cfg.Groups == nil {
		return false
	}
	if raw := pm.GetConvEvent(); len(raw) > 0 {
		cid, ok := convlog.PeekConv(raw)
		if !ok {
			return false
		}
		c, ok := e.cfg.Groups(cid)
		return ok && c.Kind == convlog.KindGroup
	}
	m, err := convlog.DecodeSync(pm.GetConvSync())
	if err != nil {
		return false
	}
	_, ok := e.groupOf(m)
	return ok
}

// LogUnsent writes to the journal that a message of the log to the account behind node was not
// taken for sending: what it was, how long, why, and the start of the node ID.
func LogUnsent(node [32]byte, pm *chatpb.PersonalMessageProto, err error) {
	kind, size := "message", 0
	var more []any
	if raw := pm.GetConvEvent(); len(raw) > 0 {
		kind, size = "event", len(raw)
		if ev, _, derr := convlog.Decode(raw); derr == nil {
			more = []any{"event_kind", ev.Kind}
		}
	} else if raw := pm.GetConvSync(); len(raw) > 0 {
		kind, size = "sync", len(raw)
		if m, derr := convlog.DecodeSync(raw); derr == nil {
			switch m.M.(type) {
			case *convlog.Sync_Hello:
				kind = "hello"
			case *convlog.Sync_Want:
				kind = "want"
			case *convlog.Sync_Events:
				kind = "events"
			case *convlog.Sync_Ihave:
				kind = "ihave"
			}
		}
	}
	slog.Warn("convsync: a message was not sent", append([]any{"kind", kind, "bytes", size, "err", err,
		"node", hex.EncodeToString(node[:4])}, more...)...)
}

// SpaceNet is a Net that also has a short way for the events of a space to a member with a session;
// *chat.Service does (SendSpace).
type SpaceNet interface {
	SendSpace(ctx context.Context, to [32]byte, m *chatpb.PersonalMessageProto) error
}

// SendSpace queues a message of a space for the account behind node.
func (n ChatNet) SendSpace(ctx context.Context, to [32]byte, m *chatpb.PersonalMessageProto) error {
	_, err := n.Svc.SendSpace(ctx, to, m)
	return err
}
