package chat

// A carrier takes an envelope one way and tells how it ended. It knows nothing of the state of the letter: what the
// result means for it is decided by the Service (set, answered, boxed).

import (
	"context"
	"errors"
)

// Parcel is an envelope on its way.
type Parcel struct {
	ID      [16]byte
	Account [32]byte
	// Device is the device the envelope is for; zero for a carrier that holds it for the account.
	Device   [32]byte
	Envelope []byte
	// it gives the try its term and pace; the mailbox also keeps on it what it knows of the anchors
	it *item
}

// ResultKind is how a carrier took a parcel.
type ResultKind uint8

const (
	Answered ResultKind = iota + 1 // the device answered DELIVER with Status
	Held                           // it lies somewhere: only a receipt says it arrived
)

// Result is what a carrier did with a parcel it did not fail.
type Result struct {
	Kind   ResultKind
	Status uint32
}

// Carrier takes parcels one way.
type Carrier interface {
	Name() string
	Send(ctx context.Context, p *Parcel) (Result, error)
}

// openCarrier sends over a session that is open; it calls nobody.
type openCarrier struct {
	s    *Service
	link OpenLink
}

func (openCarrier) Name() string { return "open" }

func (c openCarrier) Send(ctx context.Context, p *Parcel) (Result, error) {
	ctx, cancel, err := c.s.inTime(ctx, p.it)
	defer cancel()
	if err != nil {
		return Result{}, err
	}
	status, err := c.link.DeliverOpen(ctx, p.Device, p.Envelope)
	return Result{Kind: Answered, Status: status}, err
}

// callCarrier calls the device: it makes a session where there is none.
type callCarrier struct{ s *Service }

func (callCarrier) Name() string { return "call" }

func (c callCarrier) Send(ctx context.Context, p *Parcel) (Result, error) {
	ctx, cancel, err := c.s.inTime(ctx, p.it)
	defer cancel()
	if err != nil {
		return Result{}, err
	}
	status, err := c.s.cfg.Link.Deliver(ctx, p.Device, p.Envelope)
	return Result{Kind: Answered, Status: status}, err
}

// errNotStored: no anchor took the envelope; why is on the letter already.
var errNotStored = errors.New("chat: no mailbox took it")

// mailboxCarrier leaves the envelope for the account: in its queues on the anchors, or with a Mail that has none.
type mailboxCarrier struct{ s *Service }

func (mailboxCarrier) Name() string { return "mailbox" }

func (c mailboxCarrier) Send(ctx context.Context, p *Parcel) (Result, error) {
	s := c.s
	if qm, book, ok := s.queues(); ok {
		if !s.post(ctx, qm, book, p.it, p.Account, p.Envelope) {
			return Result{}, errNotStored
		}
		return Result{Kind: Held}, nil
	}
	ctx, cancel, err := s.inTime(ctx, p.it)
	defer cancel()
	if err == nil {
		err = s.dlDeposit(p.it, s.cfg.Mail.Deposit(ctx, p.Account, p.Envelope))
	}
	if err != nil {
		return Result{}, err
	}
	return Result{Kind: Held}, nil
}

// heldElsewhere offers a letter the mailbox did not take to the other holds, in their order.
func (s *Service) heldElsewhere(ctx context.Context, to [32]byte, it *item, env []byte) bool {
	for _, c := range s.cfg.Holds {
		hctx, cancel, err := s.inTime(ctx, it)
		var r Result
		if err == nil {
			r, err = c.Send(hctx, &Parcel{ID: it.ID, Account: to, Envelope: env})
		}
		cancel()
		if err != nil || r.Kind != Held {
			continue
		}
		s.mu.Lock()
		it.Full, it.toldFull, it.Why = false, false, "" // what the mailbox said of it no longer holds
		s.mu.Unlock()
		s.dlOut(it, "mailbox", c.Name(), "deposited")
		return true
	}
	return false
}
