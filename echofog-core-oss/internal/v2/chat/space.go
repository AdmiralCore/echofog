package chat

import (
	"context"
	"errors"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/dht"
)

// News of a space goes over an open session at once: no DHT lookup, no mailbox, no call, and
// workers of its own, so that neither a person's letters nor members who say nothing hold it back.
// What does not get through that way is an ordinary letter from then on.

// SpaceWait is how long an open session is waited for with an event of a space before the letter
// takes the ordinary way.
const SpaceWait = 3 * time.Second

// knownResolver is a Directory that can answer without asking far away; *KnownDir does.
type knownResolver interface {
	Known(ctx context.Context, account [32]byte) (*dht.Resolved, error)
}

var _ knownResolver = (*KnownDir)(nil)

// SendSpace queues an event or a comparison of a space for the account to.
func (s *Service) SendSpace(_ context.Context, to [32]byte, m *chatpb.PersonalMessageProto) ([16]byte, error) {
	return s.put(to, m, false, false, true)
}

// serveSpace tries the news of a space due for an account the caller has claimed.
func (s *Service) serveSpace(ctx context.Context, to [32]byte) {
	silent := false
	people := s.peopleAhead(to)
	for _, it := range s.dueOf(to, true) {
		if ctx.Err() != nil {
			return
		}
		if silent {
			s.mu.Lock()
			it.Space = false // one wait for a session that says nothing is enough
			s.mu.Unlock()
			continue
		}
		people.serve(ctx)
		silent = s.short(ctx, it)
	}
}

// short tries one item over an open session; whatever comes of it, the item is not tried that way
// again. silent: the session was written to and did not answer.
func (s *Service) short(ctx context.Context, it *item) (silent bool) {
	if s.spent(it) {
		return false
	}
	s.mu.Lock()
	it.Space = false
	first := s.startingLocked(it)
	// a session to start anew needs a lookup made for it: the ordinary way makes one
	anew := it.ForceInit || s.fresh[it.To]
	s.mu.Unlock()
	open, ok := s.cfg.Link.(OpenLink)
	if !ok || first != nil || anew {
		return false
	}
	// A comparison, a page of history among them, may be long on its way and long taken in: its
	// answer is waited for as long as any DELIVER, though the worker leaves it after SpaceWait.
	wait := SpaceWait
	if it.Sync {
		wait = DeliverTimeout
	}
	look, done := context.WithTimeout(ctx, SpaceWait)
	defer done()
	var res *dht.Resolved
	var err error
	if k, ok := s.cfg.Dir.(knownResolver); ok {
		res, err = k.Known(look, it.To)
	} else {
		res, err = s.cfg.Dir.Resolve(look, it.To)
	}
	if err != nil || res == nil || res.Devices == nil || pickPrekeys(res) == nil || !s.envelope(it, res) {
		return false
	}
	s.mu.Lock()
	device, env := it.Device, it.Env
	s.mu.Unlock()
	if !it.Sync {
		ctx = look // the lookup and the answer of an event share the one SpaceWait
	}
	send, cancel := context.WithTimeout(it.paced(ctx), wait)
	got := make(chan answer, 1)
	s.tails.Add(1)
	go func() {
		defer s.tails.Done()
		defer cancel()
		st, err := open.DeliverOpen(send, device, env)
		got <- answer{st, err}
	}()
	// the session was written to, or is being: what ends says which
	ended := func(a answer) (silent bool) {
		if errors.Is(a.err, ErrNotConnected) {
			return false // nothing was tried: the ordinary way is due now
		}
		if !s.sent(it, device, env, a.status, a.err) {
			s.retry(it, s.keepState(it))
			return true
		}
		return false
	}
	var left <-chan time.Time // never for what is waited for to its end
	if it.Sync {
		t := time.NewTimer(SpaceWait)
		defer t.Stop()
		left = t.C
	}
	select {
	case a := <-got:
		if !errors.Is(a.err, ErrNotConnected) {
			s.dlOut(it, "sent", "direct", "open-session")
		}
		return ended(a)
	case <-left:
		s.dlOut(it, "sent", "direct", "open-session")
		s.set(it, s.keepState(it), s.cfg.Now().Add(DeliverTimeout)) // not due while its answer may come
		s.tails.Add(1)
		go func() {
			defer s.tails.Done()
			ended(<-got)
		}()
		return true // the session says nothing for now: the rest takes the ordinary way
	}
}
