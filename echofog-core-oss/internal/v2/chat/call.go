package chat

// Call signals (services.md 4.3, CallSignal). A signal is a letter of the outbox like any other, so
// that it is sealed in the order of the session, but it lies on every anchor of the account at once
// and is given up after callLife: a ring that arrives later is a missed call, which the invitation
// that did arrive already says.

import (
	"context"
	"errors"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// callLife is how long a call signal is tried.
const callLife = time.Minute

// SendCall queues a call signal for the account.
func (s *Service) SendCall(to [32]byte, c *chatpb.CallSignal) ([16]byte, error) {
	if c == nil {
		return [16]byte{}, errors.New("chat: no call signal")
	}
	return s.enqueue(to, &chatpb.PersonalMessageProto{Call: c}, false)
}

// AskAddress asks the account for its current address through its recovery queue, at most once a
// day: what to do when the meeting secret this node has for it no longer finds it.
func (s *Service) AskAddress(ctx context.Context, to [32]byte) {
	if _, book, ok := s.queues(); ok {
		s.recover(ctx, book.Addresses(to), to)
	}
}
