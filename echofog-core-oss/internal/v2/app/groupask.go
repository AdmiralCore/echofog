package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"

	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
)

// The newcomer's side of an admission: the join message and to whom it goes.

func (a *App) sendJoin(ctx context.Context, to [32]byte, m joinMsg) ([16]byte, error) {
	if a.cfg.Chat == nil {
		return [16]byte{}, errors.New("app: no chat service")
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return [16]byte{}, err
	}
	return a.cfg.Chat.Send(ctx, convsync.NodeOf(to), &chatpb.PersonalMessageProto{Metadata: joinPrefix + string(raw)})
}

// chatOutbox says where a message of ours is (*chat.Service).
type chatOutbox interface {
	Status(id [16]byte) (chat.State, bool)
}

// stillQueued says whether the join message sent last to a key waits in the outbox. chat/2 repeats the
// delivery of a queued message by itself, for a week: another copy would only fill its bounded queue.
func (a *App) stillQueued(r groupRec, to string) bool {
	out, ok := a.cfg.Chat.(chatOutbox)
	if !ok {
		return false
	}
	raw, err := hex.DecodeString(r.Asks[to])
	if err != nil || len(raw) != 16 {
		return false
	}
	st, known := out.Status([16]byte(raw))
	return known && (st == chat.StateWaiting || st == chat.StateMailbox || st == chat.StateStale)
}

// askToJoin sends the join message to everybody the link names who may let us in: the maker of the
// invitation, the creator of the group and those whose admission queue it carries (one message for
// each key), whichever of them is there. A key whose last copy is still queued gets no other. It reports whether a message was taken
// for sending.
func (a *App) askToJoin(ctx context.Context, r groupRec) bool {
	self := a.cfg.Groups.cfg.Pub
	m := joinMsg{V: 1, Group: r.Genesis.GroupID, Nonce: r.Via, Pub: hex.EncodeToString(self[:])}
	var to [][32]byte
	if issuer, ok := keyOfHex(r.Issuer); ok && issuer != self {
		to = append(to, issuer)
	}
	if creator := [32]byte(r.Genesis.CreatorPub); creator != self && (len(to) == 0 || to[0] != creator) {
		to = append(to, creator)
	}
	for _, q := range r.Queues {
		if k, ok := keyOfHex(q.K); ok && k != self && !slices.Contains(to, k) {
			to = append(to, k)
		}
	}
	a.offerQueues(ctx, r.Queues) // the way into their queues, before anything is sent
	sent := false
	for _, k := range to {
		key := hex.EncodeToString(k[:])
		if !r.waitOver(a.cfg.Clock.Now()) && a.stillQueued(r, key) { // after the term the earlier ask is no reason to keep quiet
			continue
		}
		if id, err := a.sendJoin(ctx, k, m); err == nil {
			a.cfg.Groups.noteAsk(r.Genesis.GroupID, r.Via, key, hex.EncodeToString(id[:]))
			sent = true
		}
	}
	return sent
}
