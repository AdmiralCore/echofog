package chat

import (
	"context"
	"sort"
	"sync"
	"time"
)

// The passes over the outbox. A call to a device that is away takes seconds, so accounts are worked
// on side by side: one worker has an account at a time (its messages keep their order), and nobody
// waits for another account.

const (
	// passWorkers bounds the accounts Tick and Dispatch work on at once.
	passWorkers = 32
	// flushWorkers bounds the accounts one Flush works on at once.
	flushWorkers = 64
)

// Tick works on the outbox items that are due and returns when it is done with them. An account
// another pass works on is left to that pass.
func (s *Service) Tick(ctx context.Context) error {
	var wg sync.WaitGroup
	defer wg.Wait()
	for _, to := range s.pick() {
		select {
		case s.places <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
		s.start(ctx, to, &wg)
	}
	wg.Wait()
	return ctx.Err()
}

// Dispatch is Tick that does not wait for the network; the runtime calls it on a timer. What finds
// no free worker stays due. Wait returns when the workers it left are done.
func (s *Service) Dispatch(ctx context.Context) {
	for _, to := range s.pick() {
		select {
		case s.places <- struct{}{}:
		default:
			return
		}
		s.start(ctx, to, &s.work)
	}
}

// Wait waits for the workers of Dispatch. It is not called while Dispatch runs.
func (s *Service) Wait() { s.work.Wait() }

// start gives a free account to a worker; the caller has taken a place, which the worker returns.
func (s *Service) start(ctx context.Context, to [32]byte, wg *sync.WaitGroup) {
	release, _ := s.claim(to)
	if release == nil {
		<-s.places
		return
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer func() { release(); <-s.places }()
		s.serve(ctx, to)
	}()
}

// Flush pushes what is due now, for the words a stop cannot leave to the timer. The accounts in wait
// are the ones those words are for: one that another worker has is waited for, as long as ctx lasts.
// Any other account that a worker has is left to it.
func (s *Service) Flush(ctx context.Context, wait [][32]byte) {
	must := make(map[[32]byte]bool, len(wait))
	var order [][32]byte
	for _, to := range wait {
		if !must[to] {
			must[to] = true
			order = append(order, to)
		}
	}
	for _, to := range s.pick() {
		if !must[to] {
			order = append(order, to)
		}
	}
	places := make(chan struct{}, flushWorkers)
	var wg sync.WaitGroup
	for _, to := range order {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var release func()
			for {
				var held <-chan struct{}
				if release, held = s.claim(to); release != nil {
					break
				}
				if !must[to] {
					return
				}
				select {
				case <-held:
				case <-ctx.Done():
					return
				}
			}
			defer release()
			select {
			case places <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-places }()
			s.serve(ctx, to)
		}()
	}
	wg.Wait()
}

// claim takes an account for one worker. When another has it, release is nil and held is closed
// once that one lets go.
func (s *Service) claim(to [32]byte) (release func(), held <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ch, taken := s.busy[to]; taken {
		return nil, ch
	}
	ch := make(chan struct{})
	s.busy[to] = ch
	return func() {
		s.mu.Lock()
		delete(s.busy, to)
		s.mu.Unlock()
		close(ch)
	}, nil
}

// pick does the housekeeping and returns the accounts with something due that no worker has, the
// one that waits longest first. The items of an account a worker has are left alone.
func (s *Service) pick() [][32]byte {
	s.pickMu.Lock()
	defer s.pickMu.Unlock()
	now := s.cfg.Now()

	s.expireSeen(now)
	if p, ok := s.cfg.MailDir.(interface{ Prune(time.Time) }); ok {
		p.Prune(now)
	}

	s.mu.Lock()
	var due, failed []*item
	for _, it := range s.items {
		if _, taken := s.busy[it.To]; taken {
			continue
		}
		switch {
		case !it.active():
			if now.Sub(time.Unix(it.Since, 0)) > doneFor {
				s.removeLocked(it)
			}
		case it.Receipt && now.Sub(time.Unix(it.Created, 0)) > receiptLife:
			s.removeLocked(it) // a receipt that waited a day is not worth sending any more
		case now.Sub(time.Unix(it.Created, 0)) > outboxLife:
			failed = append(failed, it)
		case it.Next <= now.UnixNano():
			due = append(due, it)
		}
	}
	sortDue(due)
	var order [][32]byte
	seen := map[[32]byte]bool{}
	for _, it := range due {
		if !seen[it.To] {
			seen[it.To] = true
			order = append(order, it.To)
		}
	}
	s.mu.Unlock()
	for _, it := range failed {
		s.set(it, StateFailed, time.Time{})
	}
	return order
}

// serve attempts what is due for an account the caller has claimed, in the order it was due.
func (s *Service) serve(ctx context.Context, to [32]byte) {
	now := s.cfg.Now().UnixNano()
	s.mu.Lock()
	var due []*item
	for _, it := range s.items {
		if it.To == to && it.active() && it.Next <= now {
			due = append(due, it)
		}
	}
	sortDue(due)
	s.mu.Unlock()
	lookups := map[[32]byte]lookup{} // one lookup per account and pass, not one per item
	for _, it := range due {
		if ctx.Err() != nil {
			return
		}
		s.attempt(ctx, it, lookups)
	}
}

// sortDue orders items by when they are due, then by when they were sent. s.mu is held.
func sortDue(due []*item) {
	sort.Slice(due, func(i, j int) bool {
		if due[i].Next != due[j].Next {
			return due[i].Next < due[j].Next
		}
		return due[i].Seq < due[j].Seq
	})
}
