package chat

// What an anchor should have and does not have yet is brought to it apart from the letters that are being sent. A
// letter goes to the first anchor that takes it. The other anchors are owed it: the first one when it failed or did not
// answer, the second one after SecondAnchorAfter without a receipt. The outbox item remembers the queues it owes (it
// outlives a restart) and they are asked, with a growing pause after a refusal, until they take it, the receipt comes
// or the letter expires.

import (
	"bytes"
	"context"
	"errors"
	mrand "math/rand/v2"
	"slices"
	"sort"
	"time"
)

// The askings are made apart from the passes over the outbox: an anchor that does not answer takes a forwarding relay
// 15 s, and the letters of an account are worked on one at a time. What is kept of an anchor is kept of one account on
// it, which is its queue there: a queue is asked by one worker, and after a refusal it is left alone for a growing
// pause, whatever the number of letters that owe it. The queues of others on the same relay go on: a refusal may be
// of one queue alone, as a full one.

const (
	// hintCap is the longest pause between two askings of an anchor that stays away.
	hintCap = 15 * time.Minute
	// hintWorkers bounds the queues asked at once, and hintPerRelay those of one relay, so that a relay that is silent
	// does not take them all.
	hintWorkers  = 8
	hintPerRelay = 4
)

// hintAnchor is what is known of a queue that letters owe.
type hintAnchor struct {
	busy  bool
	fails int
	until time.Time // not asked before
}

// anchorLocked is the state of the queue q. s.mu is held.
func (s *Service) anchorLocked(q [16]byte) *hintAnchor {
	if s.hints == nil {
		s.hints = map[[16]byte]*hintAnchor{}
	}
	a := s.hints[q]
	if a == nil {
		if len(s.hints) >= maxTrackedDevices {
			clear(s.hints) // full: a queue that refuses is asked once more
		}
		a = &hintAnchor{}
		s.hints[q] = a
	}
	return a
}

// refusedLocked leaves the queue of t alone for a pause that grows with every refusal in a row. s.mu is held.
func (s *Service) refusedLocked(t MailTarget) {
	a := s.anchorLocked(t.Queue)
	a.until = s.cfg.Now().Add(s.hintPause(a.fails))
	a.fails++
	if s.away == nil || len(s.away) >= maxTrackedDevices {
		s.away = map[[16]byte]bool{}
	}
	s.away[t.Queue] = true
}

// tookLocked notes that the queue of t took a letter. s.mu is held.
func (s *Service) tookLocked(t MailTarget) {
	if a := s.hints[t.Queue]; a != nil {
		a.fails, a.until = 0, time.Time{}
	}
	delete(s.away, t.Queue)
}

// pausedLocked says whether the queue of t refused and is not asked yet. s.mu is held.
func (s *Service) pausedLocked(t MailTarget) bool {
	a := s.hints[t.Queue]
	return a != nil && s.cfg.Now().Before(a.until)
}

// oweLocked notes that the queues of before did not take the letter. s.mu is held.
func (s *Service) oweLocked(it *item, before []MailTarget, gone [][16]byte, now time.Time) {
	it.Owed, it.OwedAt = nil, 0
	if !it.letter() || it.Call {
		return // a receipt or a sync is made again when it is wanted; a call goes to every anchor at once
	}
	for _, t := range before {
		if !slices.Contains(gone, t.Queue) {
			it.Owed = append(it.Owed, t.Queue)
		}
	}
	if len(it.Owed) > 0 {
		it.OwedAt = now.Add(s.hintPause(0)).UnixNano()
		s.boundOwedLocked()
	}
}

func (s *Service) hintPause(tries int) time.Duration {
	pause := min(hintFirst<<min(tries, 8), hintCap)
	if !s.cfg.NoJitter {
		pause = time.Duration(float64(pause) * (0.8 + 0.4*mrand.Float64()))
	}
	return pause
}

// boundOwedLocked keeps the number of letters that owe an anchor that refuses within bounds, for an account and in
// all: the oldest are let go. They stay where they lie. What is on its way to an anchor that answers is not counted.
// s.mu is held.
func (s *Service) boundOwedLocked() {
	var all []*item
	for _, it := range s.items {
		if it.active() && slices.ContainsFunc(it.Owed, func(q [16]byte) bool { return s.away[q] }) {
			all = append(all, it)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Seq > all[j].Seq }) // the newest first
	mine, kept := map[[32]byte]int{}, 0
	for _, it := range all {
		mine[it.To]++
		if kept >= maxOwed || mine[it.To] > maxOwedPerAccount {
			it.Owed, it.OwedAt = nil, 0
			s.persistOrLog(it)
			s.dlOut(it, "hint-dropped", "mailbox", "queue-bound")
			continue
		}
		kept++
	}
}

// bringOwed starts the asking of the anchors the letter owes, when its time has come, and does not wait for it.
func (s *Service) bringOwed(ctx context.Context, qm QueueMail, it *item, targets []MailTarget) {
	now := s.cfg.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(it.Owed) == 0 || now.UnixNano() < it.OwedAt {
		return
	}
	next := now.Add(s.hintPause(0)) // looked at again by then, whatever happens
	for _, t := range targets {
		if !slices.Contains(it.Owed, t.Queue) {
			continue
		}
		a := s.anchorLocked(t.Queue)
		switch {
		case now.Before(a.until):
			next = a.until
		case !a.busy && s.hinting < hintWorkers && s.hintingAt[t.Relay] < hintPerRelay:
			a.busy = true
			s.hinting++
			if s.hintingAt == nil {
				s.hintingAt = map[[32]byte]int{}
			}
			s.hintingAt[t.Relay]++
			s.tails.Add(1)
			go s.bring(ctx, qm, t, a)
		}
	}
	it.OwedAt = next.UnixNano()
	s.persistOrLog(it)
}

// bring deposits in the queue t every letter that owes it, the oldest first, until none is left or the anchor refuses.
func (s *Service) bring(ctx context.Context, qm QueueMail, t MailTarget, a *hintAnchor) {
	defer s.tails.Done()
	// free is called in the same hold of s.mu as the last look for a debt, so that none is added unseen between them
	free := func() {
		a.busy = false
		s.hinting--
		if s.hintingAt[t.Relay]--; s.hintingAt[t.Relay] <= 0 {
			delete(s.hintingAt, t.Relay)
		}
	}
	for {
		s.mu.Lock()
		var it *item
		for _, o := range s.items {
			if o.active() && slices.Contains(o.Owed, t.Queue) && bytes.Equal(o.Boxed, envMark(o.Env)) &&
				(it == nil || o.Seq < it.Seq) {
				it = o
			}
		}
		if it == nil || ctx.Err() != nil {
			free()
			s.mu.Unlock()
			return
		}
		env := it.Env
		s.mu.Unlock()
		dctx, cancel, err := s.inTime(ctx, it)
		if err == nil {
			err = s.dlDeposit(it, qm.DepositTo(dctx, t, env))
		}
		cancel()
		gone := errors.Is(err, ErrNoQueue)
		s.mu.Lock()
		if err != nil && !gone {
			s.refusedLocked(t)
			s.boundOwedLocked()
			free()
			s.mu.Unlock()
			return
		}
		s.tookLocked(t)
		if s.items[it.ID] == it && it.active() {
			it.Owed = slices.DeleteFunc(it.Owed, func(q [16]byte) bool { return q == t.Queue })
			if gone {
				it.Gone = append(it.Gone, t.Queue)
			}
			s.persistOrLog(it)
		}
		s.mu.Unlock()
		if !gone {
			s.dlOut(it, "mailbox", "mailbox", "deposited")
		}
	}
}
