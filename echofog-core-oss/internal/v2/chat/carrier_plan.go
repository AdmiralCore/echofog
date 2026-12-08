package chat

// Which ways a sealed letter takes. The plan is chosen from what is known of the letter alone, without the net or the
// clock; the executor below walks it.

import (
	"context"
	"time"
)

// facts is what the choice of the ways depends on.
type facts struct {
	own      bool // a copy for a device of our own account
	recovery bool // a request for the address
	races    bool // it may go over an open session and to the mailbox at once
	boxed    bool // it lies in the mailbox already
	// behind: the letter that starts the session with the device is not confirmed yet; firstBoxed: that one is in the
	// mailbox
	behind, firstBoxed bool
}

type step uint8

const (
	stepOwn       step = iota + 1 // the ways between the devices of one account
	stepAsk                       // into the recovery queue
	stepRace                      // the open session and the mailbox
	stepCall                      // call the device; unanswered, planUnanswered says what is next
	stepKeepBoxed                 // make what is due of the deposits of a letter in the mailbox
	stepCallBack                  // call the device for it, apart from the passes
	stepFollow                    // after the first letter into the mailbox
	stepWait                      // wait for the first letter
	stepDeposit                   // the mailbox takes it once
	stepRetry                     // later
)

// planWays is the plan of a letter that is sealed.
func planWays(f facts) []step {
	switch {
	case f.own:
		return []step{stepOwn}
	case f.recovery:
		return []step{stepAsk}
	case !f.races:
		return []step{stepCall}
	case f.boxed:
		// the call that may find the device is not waited for
		return []step{stepKeepBoxed, stepCallBack}
	case f.behind && f.firstBoxed:
		// it follows the first into the mailbox, the only way on which it cannot get there first
		return []step{stepFollow}
	case f.behind:
		return []step{stepWait} // the first is nowhere yet
	}
	return []step{stepRace}
}

// planUnanswered is the plan after a call nobody answered. only: the envelope is for one device, which no mailbox of
// the account could pick out.
func planUnanswered(only, boxed bool) []step {
	switch {
	case only:
		return []step{stepRetry}
	case boxed:
		return []step{stepKeepBoxed}
	}
	return []step{stepDeposit}
}

// leg is one attempt to send a sealed letter.
type leg struct {
	it         *item
	to, device [32]byte
	env        []byte
	queues     []MailTarget // of an own device
	behind     bool
	firstNext  int64 // when the first letter is due
}

func (s *Service) walk(ctx context.Context, l *leg, plan []step) {
	for _, st := range plan {
		s.take(ctx, l, st)
	}
}

func (s *Service) take(ctx context.Context, l *leg, st step) {
	it := l.it
	switch st {
	case stepOwn:
		s.sendToOwn(ctx, it, l.device, l.env, l.queues, l.behind)
	case stepAsk:
		s.ask(ctx, it, l.to, l.env)
	case stepRace:
		s.race(ctx, s.cfg.Link.(OpenLink), it, l.to, l.device, l.env)
	case stepCall:
		s.callFirst(ctx, l)
	case stepKeepBoxed:
		s.keepBoxed(ctx, it, l.to, l.env)
	case stepCallBack:
		s.callBack(ctx, it, l.device, l.env)
	case stepFollow:
		if !s.deposit(ctx, l.to, it, l.env, CallAfter) {
			s.retry(it, s.keepState(it))
		}
	case stepWait:
		s.set(it, s.keepState(it), time.Unix(0, max(l.firstNext, s.cfg.Now().Add(time.Second).UnixNano())))
	case stepDeposit:
		// not reachable directly: the recipient's receipt confirms what the mailbox took
		if !s.deposit(ctx, l.to, it, l.env, mailboxRetry) {
			s.retry(it, StateWaiting)
		}
	case stepRetry:
		s.retry(it, StateWaiting)
	}
}

func (s *Service) callFirst(ctx context.Context, l *leg) {
	it := l.it
	s.dlOut(it, "sent", "direct", "call")
	status, err := s.deliver(ctx, it, l.device, l.env)
	if s.sent(it, l.device, l.env, status, err) {
		return
	}
	// The writers of the envelope (invalidate, forceFresh) may drop it between the failed delivery and the mailbox
	// hand-off: read what Mail gets under s.mu (ЧМ-6).
	s.mu.Lock()
	next := leg{it: it, to: it.To, device: l.device, env: it.Env}
	boxed := s.boxedLocked(it)
	s.mu.Unlock()
	s.walk(ctx, &next, planUnanswered(len(it.Only) == 32, boxed))
}
