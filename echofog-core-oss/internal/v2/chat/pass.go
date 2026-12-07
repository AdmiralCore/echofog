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
	// spaceWorkers bounds the accounts news of a space goes to at once, apart from passWorkers: a
	// space of fifty is written to in one go.
	spaceWorkers = 64
)

// Tick works on the outbox items that are due and returns when it is done with them: news of
// spaces over the open sessions first, then the rest. An account another pass works on is left to
// that pass.
func (s *Service) Tick(ctx context.Context) error {
	s.replay(ctx)
	s.sendDueReceipts()
	var wg sync.WaitGroup
	defer wg.Wait()
	_, short := s.pick()
	for _, to := range short {
		select {
		case s.spaces <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
		s.start(ctx, to, s.spaces, s.serveSpace, &wg)
	}
	wg.Wait()
	normal, _ := s.pick()
	for _, to := range normal {
		select {
		case s.places <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
		s.start(ctx, to, s.places, s.serve, &wg)
	}
	wg.Wait()
	return ctx.Err()
}

// Dispatch is Tick that does not wait for the network; the runtime calls it on a timer. What finds
// no free worker stays due. Wait returns when the workers it left are done.
func (s *Service) Dispatch(ctx context.Context) {
	s.replay(ctx)
	s.sendDueReceipts()
	s.sendListMail(ctx)
	s.tails.Add(1)
	go func() {
		defer s.tails.Done()
		s.sendListMail(ctx)
	}()
	normal, short := s.pick()
	s.startFree(ctx, short, s.spaces, s.serveSpace)
	s.startFree(ctx, normal, s.places, s.serve)
}

// startFree gives the accounts to the workers that are free.
func (s *Service) startFree(ctx context.Context, accounts [][32]byte, places chan struct{}, serve func(context.Context, [32]byte)) {
	for _, to := range accounts {
		select {
		case places <- struct{}{}:
		default:
			return
		}
		s.start(ctx, to, places, serve, &s.work)
	}
}

// Wait waits for the workers of Dispatch and for what the passes did not wait for. It is not called
// while a pass runs.
func (s *Service) Wait() {
	s.work.Wait()
	s.tails.Wait()
}

// start gives a free account to a worker; the caller has taken a place, which the worker returns.
func (s *Service) start(ctx context.Context, to [32]byte, places chan struct{}, serve func(context.Context, [32]byte), wg *sync.WaitGroup) {
	release, _ := s.claim(to)
	if release == nil {
		<-places
		return
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer func() {
			release()
			<-places
			if places == s.spaces {
				s.notify() // what did not go the short way, or found no place for it, is due
			}
		}()
		serve(ctx, to)
	}()
}

// Flush pushes what is due now for these accounts and for no other: the words a stop cannot leave
// to the timer. An account a worker has is waited for. Nothing is waited for longer than ctx lasts.
func (s *Service) Flush(ctx context.Context, accounts [][32]byte) {
	places := make(chan struct{}, flushWorkers)
	seen := make(map[[32]byte]bool, len(accounts))
	var wg sync.WaitGroup
	for _, to := range accounts {
		if seen[to] {
			continue
		}
		seen[to] = true
		wg.Add(1)
		go func() {
			defer wg.Done()
			var release func()
			for {
				var held <-chan struct{}
				if release, held = s.claim(to); release != nil {
					break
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
			s.serveSpace(ctx, to)
			s.serve(ctx, to)
		}()
	}
	wg.Wait()
}

// Woken is signalled when something is due now: a letter was queued, a way to an account came, or a
// worker ended with a letter due for its account. The node runs Dispatch on it; its timer stays as
// the net under it. The signal is one place, not a queue: the wakes of a burst are one.
func (s *Service) Woken() <-chan struct{} { return s.wake }

func (s *Service) notify() {
	select {
	case s.wake <- struct{}{}:
	default: // one is waiting
	}
}

// notifyAccount wakes the dispatcher for something due for an account. A worker that has the
// account may be past looking for it: it then wakes the dispatcher when it lets go.
func (s *Service) notifyAccount(to [32]byte) {
	s.mu.Lock()
	if _, taken := s.busy[to]; taken {
		s.again[to] = true
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	s.notify()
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
		again := s.again[to]
		delete(s.again, to)
		s.mu.Unlock()
		close(ch)
		if again {
			s.notify()
		}
	}, nil
}

// pick does the housekeeping and returns the accounts with something due that no worker has, the
// one that waits longest first: normal for the ordinary way, short for news of a space. The items of an account a worker has are left alone.
func (s *Service) pick() (normal, short [][32]byte) {
	s.pickMu.Lock()
	defer s.pickMu.Unlock()
	now := s.cfg.Now()

	s.expireSeen(now)
	if p, ok := s.cfg.MailDir.(interface{ Prune(time.Time) }); ok {
		p.Prune(now)
	}
	s.settleAllDeferred()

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
			s.dropOverLocked(it) // a receipt that waited a day is not worth sending any more
		case s.overLocked(it):
			s.dropOverLocked(it) // a call signal that did not arrive in time is of no use any more
		case now.Sub(time.Unix(it.Created, 0)) > outboxLife:
			s.startAnewLocked(it) // a mailbox that has its envelope keeps it no longer either
			failed = append(failed, it)
		case it.Next <= now.UnixNano():
			due = append(due, it)
		}
	}
	sortDue(due)
	seen := [2]map[[32]byte]bool{{}, {}}
	for _, it := range due {
		list, had := &normal, seen[0]
		if it.Space {
			list, had = &short, seen[1]
		}
		if !had[it.To] {
			had[it.To] = true
			*list = append(*list, it.To)
		}
	}
	s.mu.Unlock()
	for _, it := range failed {
		s.fail(it, "expired")
	}
	return normal, short
}

// serve attempts what is due for an account the caller has claimed, in the order it was due.
func (s *Service) serve(ctx context.Context, to [32]byte) {
	people := s.peopleAhead(to)
	for _, it := range s.dueOf(to, false) {
		if it.bulk() {
			people.serve(ctx)
		}
		if ctx.Err() != nil {
			return
		}
		if !people.tried[it] {
			s.attempt(ctx, it, people.lookups)
		}
	}
}

// lettersAhead is how many letters of people a pass takes before each item of catch-up.
const lettersAhead = 3

// fromPerson says whether the item is a letter of a person that has not been tried to an end yet: what the node says
// of itself, a receipt among it, keeps its place. s.mu is held.
func (it *item) fromPerson() bool {
	return !it.bulk() && !it.Control && !it.Receipt && !it.Recovery && it.State == StateWaiting
}

// ahead serves the letters of people due for an account while a pass works through its pages: they do not wait for
// the last of a history.
type ahead struct {
	s       *Service
	to      [32]byte
	tried   map[*item]bool
	lookups map[[32]byte]lookup // one lookup per account and pass, not one per item
}

func (s *Service) peopleAhead(to [32]byte) *ahead {
	return &ahead{s: s, to: to, tried: map[*item]bool{}, lookups: map[[32]byte]lookup{}}
}

// serve goes before each item of catch-up: it attempts up to lettersAhead of the letters due now, each with
// what the node queued before it to say of itself, an introduction among it. Receipts keep their place.
func (a *ahead) serve(ctx context.Context) {
	var due, own []*item
	now := a.s.cfg.Now().UnixNano()
	a.s.mu.Lock()
	for _, it := range a.s.items {
		if it.To != a.to || it.Space || !it.active() || it.Next > now || a.tried[it] {
			continue
		}
		switch {
		case it.fromPerson():
			due = append(due, it)
		case !it.bulk() && it.Control && !it.Receipt && !it.Recovery:
			own = append(own, it)
		}
	}
	sortDue(due)
	sortDue(own)
	a.s.mu.Unlock()
	for _, it := range due[:min(len(due), lettersAhead)] {
		for _, o := range own {
			if o.Seq < it.Seq {
				a.try(ctx, o)
			}
		}
		a.try(ctx, it)
	}
}

// try attempts the item once in the pass.
func (a *ahead) try(ctx context.Context, it *item) {
	if ctx.Err() != nil || a.tried[it] {
		return
	}
	a.tried[it] = true
	a.s.attempt(ctx, it, a.lookups)
}

// dueOf is what is due for an account by one of the two ways, in the order it was due.
func (s *Service) dueOf(to [32]byte, space bool) []*item {
	now := s.cfg.Now().UnixNano()
	s.mu.Lock()
	var due []*item
	for _, it := range s.items {
		if it.To == to && it.Space == space && it.active() && it.Next <= now {
			due = append(due, it)
		}
	}
	sortDue(due)
	s.mu.Unlock()
	return due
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
