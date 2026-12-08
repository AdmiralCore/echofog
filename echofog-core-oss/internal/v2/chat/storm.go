package chat

import (
	"slices"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/retry"
)

// What follows the return of the network (RETRY-STORM-1): everything that waits is brought forward,
// but not to one instant. Each account starts after a pause of its own drawn from retry.ReturnSpread,
// so that many nodes which lost one entry node do not come back to it together; the first letters go
// then, the rest follow one by one in the order they were sent.
const (
	returnBurst = 20
	returnGap   = 20 * time.Millisecond
	// unknownAfter attempts, an account the directory does not know is looked up every unknownEvery.
	unknownAfter = 6
	unknownEvery = 5 * time.Minute
)

// spreadLocked schedules the waiting items after a return and gives the accounts that are due now.
// A call signal is not held back: it is of no use late. s.mu is held.
func (s *Service) spreadLocked(waiting []*item, now int64) (due [][32]byte) {
	slices.SortFunc(waiting, func(a, b *item) int { return int(int64(a.Seq) - int64(b.Seq)) })
	start := map[[32]byte]int64{}
	n := 0
	for _, it := range waiting {
		if it.Call {
			it.Next = now
			due = append(due, it.To)
			continue
		}
		at, ok := start[it.To]
		if !ok {
			at = now
			if !s.cfg.NoJitter {
				at += int64(retry.Spread(retry.ReturnSpread))
			}
			start[it.To] = at
		}
		target := at + int64(max(0, n-returnBurst+1))*int64(returnGap)
		n++
		// one scheduled by an earlier return, not tried since, is only ever brought nearer: reports that
		// follow each other must not put it off for good
		if it.returned == 0 || it.Next != it.returned || target < it.Next {
			it.Next = target
		}
		it.returned = it.Next
		if it.Next <= now {
			due = append(due, it.To)
		}
	}
	return due
}

// The outbox is looked at on a tick of seconds; the letters of a return are due returnGap apart, so a
// timer of its own wakes the dispatcher for each. One that is overdue by more than paceLate is left to
// the tick.
const paceLate = 2 * time.Second

// armPaceLocked sets the timer for the next letter a return scheduled, if there is one. s.mu is held.
func (s *Service) armPaceLocked() {
	now := s.cfg.Now().UnixNano()
	next := int64(0)
	for _, it := range s.items {
		if it.returned == 0 || it.Next != it.returned || !it.active() || it.Next < now-int64(paceLate) {
			continue
		}
		if next == 0 || it.Next < next {
			next = it.Next
		}
	}
	if next == 0 {
		return
	}
	d := max(time.Duration(next-now), returnGap)
	if s.pacer == nil {
		s.pacer = time.AfterFunc(d, s.paced)
		return
	}
	s.pacer.Reset(d)
}

func (s *Service) paced() {
	s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.armPaceLocked()
}

// said is what of the failures of one item the journal has had since their reason last changed.
type said struct {
	reason string
	lines  map[string]bool
}

type journalMemory struct {
	mu sync.Mutex
	of map[[16]byte]*said
}

func (m *journalMemory) forget(id [16]byte) {
	m.mu.Lock()
	delete(m.of, id)
	m.mu.Unlock()
}

// worthSaying holds back the lines every attempt repeats: each is written once, and again when the
// reason of the failure changes.
func (s *Service) worthSaying(it *item, state, path, reason string) bool {
	m := &s.journal
	switch state {
	case "sent", "no-answer", "not-sent", "retry", "deposit-refused":
	case "delivered", "failed":
		m.forget(it.ID)
		return true
	default:
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.of == nil {
		m.of = map[[16]byte]*said{}
	}
	e := m.of[it.ID]
	if e == nil {
		e = &said{lines: map[string]bool{}}
		m.of[it.ID] = e
	}
	if state == "not-sent" || state == "deposit-refused" {
		if e.reason != "" && e.reason != reason {
			clear(e.lines)
		}
		e.reason = reason
	}
	key := state + "|" + path + "|" + reason
	if e.lines[key] {
		return false
	}
	e.lines[key] = true
	return true
}
