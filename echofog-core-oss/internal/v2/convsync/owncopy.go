package convsync

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// Copies of a direct chat for the other devices of one account (MULTIDEVICE-SPEC-1 step 4). A device that writes in a
// direct chat sends the event itself, as it sent it to the contact, to its own other devices, with the contact's node in
// the metadata (the chat of the event is the account's with that contact). The other device takes it into its log like
// any event of the chat: the log checks the signature and the chat, so a copy can bring nothing a contact could not.
// It is a wire (it has metadata): no letter of a person, it is shown nowhere by itself.

// OwnCopyPrefix opens the metadata of a copy of an outgoing message for the other devices of the account.
const OwnCopyPrefix = "fogself1:"

// OwnCopyLife is how long a copy is tried: what a device is away longer than that is brought by the sync of the logs.
const OwnCopyLife = 24 * time.Hour

// Own writes to the other devices of this account (*chat.Service does).
type Own interface {
	SendOwn(m *chatpb.PersonalMessageProto, life time.Duration) int
}

// copyOwn sends an event of a direct chat to the other devices.
func (e *Engine) copyOwn(c convlog.Conv, raw []byte) { e.copyBy(e.cfg.Own.SendOwn, c, raw) }

func (e *Engine) copyBy(send func(*chatpb.PersonalMessageProto, time.Duration) int, c convlog.Conv, raw []byte) {
	e.mu.Lock()
	pub, ok := e.byID[c.Peer]
	e.mu.Unlock()
	if !ok {
		return
	}
	node := NodeOf(pub)
	send(&chatpb.PersonalMessageProto{ConvEvent: raw, Metadata: OwnCopyPrefix + hex.EncodeToString(node[:])}, OwnCopyLife)
}

// ErrBusy says a copy was not taken because too many came at once: it is to come again.
var ErrBusy = errors.New("convsync: too many copies at once")

// TakeOwn takes a copy another device of this account sent (chat/2 has checked that the device is in the signed list of
// the account). It reports whether pm was a copy; an error only for what is to come again: it could not be written down,
// or it is over the rate (ErrBusy). Whatever the copy names that does not fit, the log refuses.
func (e *Engine) TakeOwn(ctx context.Context, pm *chatpb.PersonalMessageProto) (bool, error) {
	hexNode, ok := strings.CutPrefix(pm.GetMetadata(), OwnCopyPrefix)
	raw := pm.GetConvEvent()
	if !ok || len(raw) == 0 {
		return false, nil
	}
	own := NodeOf(e.cfg.Pub)
	if !e.limit.AllowAt(own, 1, e.now()) {
		return true, ErrBusy
	}
	b, err := hex.DecodeString(hexNode)
	if err != nil || len(b) != 32 {
		return true, nil
	}
	peer, ok := e.pubOf(ctx, [32]byte(b))
	if !ok || peer == e.cfg.Pub {
		return true, nil
	}
	c := e.DM(peer)
	if cid, ok := convlog.PeekConv(raw); !ok || cid != c.ID {
		return true, nil
	}
	if _, err := e.accept(ctx, Origin{}, c, raw); errors.Is(err, convlog.ErrStore) {
		return true, err
	}
	return true, nil
}

// CopyIncoming passes an event a contact sent in the direct chat to the other devices of the account: the contact writes
// to one of them. What is not of that chat is left alone.
func (e *Engine) CopyIncoming(ctx context.Context, from [32]byte, raw []byte) {
	if e.cfg.Own == nil || len(raw) == 0 {
		return
	}
	pub, ok := e.pubOf(ctx, from)
	if !ok || pub == e.cfg.Pub {
		return
	}
	c := e.DM(pub)
	if cid, ok := convlog.PeekConv(raw); ok && cid == c.ID {
		send := e.cfg.Own.SendOwn
		if low, ok := e.cfg.Own.(interface {
			SendOwnLow(*chatpb.PersonalMessageProto, time.Duration) int
		}); ok {
			send = low.SendOwnLow
		}
		e.copyBy(send, c, raw)
	}
}
