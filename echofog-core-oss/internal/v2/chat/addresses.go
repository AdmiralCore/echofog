package chat

import (
	"context"
	"errors"
)

// PeerAddresses is where an account receives mail while it is away.
type PeerAddresses struct {
	// Private are its private queues, one on each anchor, the first anchor first (at most two).
	Private []MailTarget
	// Recovery are its long-lived queues for "send me your current address".
	Recovery []MailTarget
}

// Addresses says where an account receives mail while away.
type Addresses interface {
	Addresses(peer [32]byte) PeerAddresses
}

// QueueMail is a Mail that deposits into a queue the caller names.
type QueueMail interface {
	Mail
	DepositTo(ctx context.Context, t MailTarget, envelope []byte) error
}

// Reacher looks for a newer address of an account in the spaces shared with it.
type Reacher interface {
	Reach(ctx context.Context, peer [32]byte)
}

var (
	// ErrNoQueue is a mailbox relay that does not know the queue.
	ErrNoQueue = errors.New("chat: the mailbox relay does not know the queue")
	// ErrQueueFull is a queue that takes no more for now: the address stands.
	ErrQueueFull = errors.New("chat: the queue is full")
)

// Detail is Status with the reason of the last failure.
func (s *Service) Detail(id [16]byte) (State, string, bool) {
	st, ok := s.Status(id)
	return st, "", ok
}
