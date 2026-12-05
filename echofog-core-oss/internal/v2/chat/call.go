package chat

// Call signals (services.md 4.3, CallSignal). A signal is a letter of the outbox like any other, so
// that it is sealed in the order of the session, but it lies on every anchor of the account at once
// and is given up after callLife: a ring that arrives later is a missed call, which the invitation
// that did arrive already says. No way takes it later than that, and the invitations of one call all
// end with the first of them.

import (
	"context"
	"encoding/hex"
	"errors"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

const (
	// callLife is how long a call signal is tried: as long as a call that nobody answers lasts.
	callLife = 45 * time.Second
	// roomLife is how long an announcement of a room is tried: it speaks of the moment it was made in,
	// and carries no time its reader could judge it by.
	roomLife = time.Minute
)

var errCallOver = errors.New("chat: the time of the call signal is over")

// SendCall queues a call signal for the account.
func (s *Service) SendCall(to [32]byte, c *chatpb.CallSignal) ([16]byte, error) {
	if c == nil {
		return [16]byte{}, errors.New("chat: no call signal")
	}
	return s.enqueue(to, &chatpb.PersonalMessageProto{Call: c}, false)
}

// inviteEnd is when the invitations of the call stop leaving: callLife after the first one.
// s.mu is held.
func (s *Service) inviteEnd(callID string, now time.Time) time.Time {
	for id, end := range s.inviting {
		if now.Sub(end) > callLife {
			delete(s.inviting, id)
		}
	}
	end, ok := s.inviting[callID]
	if !ok {
		end = now.Add(callLife)
		s.inviting[callID] = end
	}
	return end
}

// overLocked says whether the item is one of a limited time, a call signal or an announcement of a
// room, whose time is over. s.mu is held.
func (s *Service) overLocked(it *item) bool {
	return it.Until != 0 && s.cfg.Now().UnixNano() >= it.Until
}

// anewPrefix keys the accounts the next letter to which starts the chat session anew.
const anewPrefix = "anew:"

func anewKey(node [32]byte) []byte { return []byte(anewPrefix + hex.EncodeToString(node[:])) }

// dropOverLocked removes an item whose time is over: a call signal, an announcement or a receipt.
// With one that starts the chat session goes all the recipient could learn the session from, unless
// its envelope lies in a mailbox. s.mu is held.
func (s *Service) dropOverLocked(it *item) {
	lies := len(it.Env) > 0 && s.boxedLocked(it)
	s.removeLocked(it)
	if !lies {
		s.startAnewLocked(it)
	}
}

// startAnewLocked follows the end of an item that may have started the chat session and is not
// confirmed: the other letters of the account, and those written later, a restart in between or not,
// start a new one. s.mu is held.
func (s *Service) startAnewLocked(it *item) {
	if !it.Init || !it.active() {
		return
	}
	s.markFreshLocked(it.To)
	_ = s.cfg.Store.Put(anewKey(it.To), it.To[:])
	for _, o := range s.items {
		if o != it && o.To == it.To && o.active() && len(o.Env) > 0 {
			o.Env, o.Next = nil, s.cfg.Now().UnixNano()
			s.resizeLocked(o)
			_ = s.persist(o)
		}
	}
}

// spent removes an item whose time is over and says whether it did, or was gone already.
func (s *Service) spent(it *item) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.overLocked(it) {
		return false
	}
	if s.items[it.ID] == it {
		s.dropOverLocked(it)
	}
	return true
}

// inTime bounds one try to send the item: that of an item of a limited time ends with it, and none is
// made after it. It does not remove the item: that is for who has the account (attempt, pick).
func (s *Service) inTime(ctx context.Context, it *item) (context.Context, context.CancelFunc, error) {
	if it.Until == 0 {
		return ctx, func() {}, nil
	}
	s.mu.Lock()
	over := s.overLocked(it)
	s.mu.Unlock()
	if over {
		return ctx, func() {}, errCallOver
	}
	ctx, cancel := context.WithTimeout(ctx, time.Unix(0, it.Until).Sub(s.cfg.Now()))
	return ctx, cancel, nil
}

// deliver is Link.Deliver of an item.
func (s *Service) deliver(ctx context.Context, it *item, device [32]byte, env []byte) (uint32, error) {
	ctx, cancel, err := s.inTime(ctx, it)
	defer cancel()
	if err != nil {
		return 0, err
	}
	return s.cfg.Link.Deliver(ctx, device, env)
}

// AskAddress asks the account for its current address through its recovery queue, as often as
// recover lets it: what to do when the meeting secret this node has for it no longer finds it.
func (s *Service) AskAddress(ctx context.Context, to [32]byte) {
	if _, book, ok := s.queues(); ok {
		s.recover(ctx, book.Addresses(to), to, true)
	}
}
