package chat

// What an anchor that should have a letter did not take is brought to it later. A letter goes to the first anchor
// that takes it; when that is not the first of the recipient's, the first one failed or did not answer, and with the
// letter on one anchor alone it is lost, or a day late, when that one dies. The outbox item remembers the queues it
// owes (it outlives a restart) and asks them with a growing pause until they take it, the receipt comes or the
// letter expires.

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
// 15 s, and the letters of an account are worked on one at a time. An anchor is asked by one worker, and after a
// refusal it is left alone for a growing pause, whatever the number of letters that owe it.

const (
	// hintCap is the longest pause between two askings of an anchor that stays away.
	hintCap = 15 * time.Minute
	// hintWorkers bounds the anchors asked at once.
	hintWorkers = 8
)

// hintAnchor is what is known of an anchor that letters owe.
type hintAnchor struct {
	busy  bool
	fails int
	until time.Time // not asked before
}

// anchorLocked is the state of the anchor of node. s.mu is held.
func (s *Service) anchorLocked(node [32]byte) *hintAnchor {
	if s.hints == nil {
		s.hints = map[[32]byte]*hintAnchor{}
	}
	a := s.hints[node]
	if a == nil {
		if len(s.hints) >= maxTrackedDevices {
			clear(s.hints) // full: an anchor that is away is asked once more
		}
		a = &hintAnchor{}
		s.hints[node] = a
	}
	return a
}

// refusedLocked leaves the anchor alone for a pause that grows with every refusal in a row. s.mu is held.
func (s *Service) refusedLocked(a *hintAnchor) {
	a.fails++
	a.until = s.cfg.Now().Add(s.hintPause(a.fails))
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
		s.boundOwedLocked(it.To)
	}
}

func (s *Service) hintPause(tries int) time.Duration {
	pause := min(hintFirst<<min(tries, 8), hintCap)
	if !s.cfg.NoJitter {
		pause = time.Duration(float64(pause) * (0.8 + 0.4*mrand.Float64()))
	}
	return pause
}

// boundOwedLocked keeps the number of letters that owe an anchor within bounds, for the account to and in all: the
// oldest are let go. They stay where they lie. s.mu is held.
func (s *Service) boundOwedLocked(to [32]byte) {
	var all []*item
	for _, it := range s.items {
		if len(it.Owed) > 0 && it.active() {
			all = append(all, it)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Seq > all[j].Seq }) // the newest first
	mine, kept := 0, 0
	for _, it := range all {
		if it.To == to {
			mine++
		}
		if kept >= maxOwed || it.To == to && mine > maxOwedPerAccount {
			it.Owed, it.OwedAt = nil, 0
			_ = s.persist(it)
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
		a := s.anchorLocked(t.Relay)
		switch {
		case now.Before(a.until):
			next = a.until
		case !a.busy && s.hinting < hintWorkers:
			a.busy = true
			s.hinting++
			s.tails.Add(1)
			go s.bring(ctx, qm, t, a)
		}
	}
	it.OwedAt = next.UnixNano()
	_ = s.persist(it)
}

// bring deposits in the queue t every letter that owes it, the oldest first, until none is left or the anchor refuses.
func (s *Service) bring(ctx context.Context, qm QueueMail, t MailTarget, a *hintAnchor) {
	defer s.tails.Done()
	defer func() {
		s.mu.Lock()
		a.busy = false
		s.hinting--
		s.mu.Unlock()
	}()
	for ctx.Err() == nil {
		s.mu.Lock()
		var it *item
		for _, o := range s.items {
			if o.active() && slices.Contains(o.Owed, t.Queue) && bytes.Equal(o.Boxed, envMark(o.Env)) &&
				(it == nil || o.Seq < it.Seq) {
				it = o
			}
		}
		var env []byte
		if it != nil {
			env = it.Env
		}
		s.mu.Unlock()
		if it == nil {
			return
		}
		dctx, cancel, err := s.inTime(ctx, it)
		if err == nil {
			err = s.dlDeposit(it, qm.DepositTo(dctx, t, env))
		}
		cancel()
		gone := errors.Is(err, ErrNoQueue)
		s.mu.Lock()
		if err != nil && !gone {
			s.refusedLocked(a)
			s.mu.Unlock()
			return
		}
		a.fails, a.until = 0, time.Time{}
		if s.items[it.ID] == it && it.active() {
			it.Owed = slices.DeleteFunc(it.Owed, func(q [16]byte) bool { return q == t.Queue })
			if gone {
				it.Gone = append(it.Gone, t.Queue)
			}
			_ = s.persist(it)
		}
		s.mu.Unlock()
		if !gone {
			s.dlOut(it, "mailbox", "mailbox", "deposited")
		}
	}
}
