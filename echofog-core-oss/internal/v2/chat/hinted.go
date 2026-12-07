package chat

// What an anchor that should have a letter did not take is brought to it later. A letter goes to the first anchor
// that takes it; when that is not the first of the recipient's, the first one failed or did not answer, and with the
// letter on one anchor alone it is lost, or a day late, when that one dies. The outbox item remembers the queues it
// owes (it outlives a restart) and asks them with a growing pause until they take it, the receipt comes or the
// letter expires.

import (
	"context"
	"errors"
	mrand "math/rand/v2"
	"slices"
	"sort"
	"time"
)

// hintCap is the longest pause between two askings of an anchor that stays away.
const hintCap = 15 * time.Minute

// oweLocked notes that the queues of before did not take the letter. s.mu is held.
func (s *Service) oweLocked(it *item, before []MailTarget, gone [][16]byte, now time.Time) {
	it.Owed, it.OwedTries, it.OwedAt = nil, 0, 0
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
			it.Owed, it.OwedAt, it.OwedTries = nil, 0, 0
			_ = s.persist(it)
			s.dlOut(it, "hint-dropped", "mailbox", "queue-bound")
			continue
		}
		kept++
	}
}

// bringOwed asks the queues the letter owes, when their time has come.
func (s *Service) bringOwed(ctx context.Context, qm QueueMail, it *item, targets []MailTarget, env []byte) {
	now := s.cfg.Now()
	s.mu.Lock()
	owed := slices.Clone(it.Owed)
	due := len(owed) > 0 && now.UnixNano() >= it.OwedAt
	s.mu.Unlock()
	if !due {
		return
	}
	var left, gone [][16]byte
	for _, t := range targets {
		if !slices.Contains(owed, t.Queue) {
			continue
		}
		dctx, cancel, err := s.inTime(ctx, it)
		if err == nil {
			err = s.dlDeposit(it, qm.DepositTo(dctx, t, env))
		}
		cancel()
		switch {
		case err == nil:
			s.dlOut(it, "mailbox", "mailbox", "deposited")
		case errors.Is(err, ErrNoQueue):
			gone = append(gone, t.Queue)
		default:
			left = append(left, t.Queue)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.items[it.ID] != it || !it.active() {
		return
	}
	it.Gone = append(it.Gone, gone...)
	it.Owed = left
	it.OwedTries++
	it.OwedAt = now.Add(s.hintPause(it.OwedTries)).UnixNano()
	_ = s.persist(it)
}
