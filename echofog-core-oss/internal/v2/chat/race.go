package chat

// A letter goes two ways and the first success counts: over a session that is open, and through the
// mailbox of the contact, where it lies from the start. A receipt and a sync of conversations go to
// the mailbox only when the session does not answer. Nothing waits for a call to the device before the mailbox has the letter
// (services.md 5.3). The recipient takes one copy and answers "duplicate" to the other.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

const (
	// DirectHedge is how long a DELIVER over an open session has a receipt or a sync to itself. With no
	// answer by then, or an error, it goes to the mailbox as well; with a session that answers,
	// nothing is deposited and no quota is spent.
	DirectHedge = 300 * time.Millisecond
	// CallAfter is how long after a deposit a letter with no receipt gets one attempt that calls
	// the device; the attempts after it keep the pace of the mailbox.
	CallAfter = 10 * time.Second
	// raceMax is the largest receipt or sync that goes two ways.
	raceMax = 16 << 10
	// callLanes bounds the accounts that are called for letters in the mailbox at once.
	callLanes = passWorkers
)

// ErrNotConnected is OpenLink's answer when there is no session to write to.
var ErrNotConnected = errors.New("chat: no open session with the device")

// OpenLink is a Link that can send over a session it already has. DeliverOpen calls nobody.
type OpenLink interface {
	Link
	DeliverOpen(ctx context.Context, device [32]byte, envelope []byte) (uint32, error)
}

func envMark(env []byte) []byte {
	h := sha256.Sum256(env)
	return h[:8]
}

// boxedLocked says whether the envelope the item has now is in the mailbox and still trusted there.
// s.mu is held.
func (s *Service) boxedLocked(it *item) bool {
	return it.State == StateMailbox && s.cfg.Now().Sub(time.Unix(it.Since, 0)) <= mailboxFor &&
		(len(it.Boxed) == 0 || len(it.Env) == 0 || bytes.Equal(it.Boxed, envMark(it.Env)))
}

// letter says whether the item is the letter of a person: it always goes to the mailbox.
func (it *item) letter() bool { return !it.Wire && !it.Control && !it.Sync }

// races says whether the item may go two ways: the letter of a person, or a receipt or a sync that
// is not too large.
func (it *item) races() bool {
	return it.letter() || !it.Wire && (it.Receipt || it.Sync) && len(it.Plain) <= raceMax
}

// startingLocked returns another letter to the same device that starts the chat session and is not
// confirmed yet. s.mu is held.
func (s *Service) startingLocked(it *item) *item {
	if it.Init {
		return nil
	}
	for _, o := range s.items {
		if o != it && o.Init && o.To == it.To && o.Device == it.Device && o.active() {
			return o
		}
	}
	return nil
}

// deposit hands the envelope to the mailbox and reports whether it took it. The item then waits
// there and is due again after next.
func (s *Service) deposit(ctx context.Context, to [32]byte, it *item, env []byte, next time.Duration) bool {
	if s.cfg.Mail == nil || len(env) == 0 {
		return false
	}
	_, _, queued := s.queues()
	if _, err := (mailboxCarrier{s}).Send(ctx, &Parcel{ID: it.ID, Account: to, Envelope: env, it: it}); err != nil {
		if s.heldElsewhere(ctx, to, it, env) {
			s.boxed(it, env, s.cfg.Now().Add(next))
			return true
		}
		if !errors.Is(err, errNotStored) {
			s.why(it, err.Error())
		}
		return false
	}
	if queued {
		s.boxed(it, env, s.nextDue(it, next))
		return true
	}
	s.boxed(it, env, s.cfg.Now().Add(next))
	s.dlOut(it, "mailbox", "mailbox", "deposited")
	return true
}

// boxed records that env is in the mailbox. A letter that is delivered or failed by now stays so.
func (s *Service) boxed(it *item, env []byte, next time.Time) {
	s.mu.Lock()
	if s.items[it.ID] != it || !it.active() {
		s.mu.Unlock()
		return
	}
	// an envelope made anew does not give the letter a new term: it counts from the first deposit
	if it.State != StateMailbox || it.Resealed == 0 {
		it.Since = s.cfg.Now().Unix()
	}
	it.State, it.Boxed, it.Next = StateMailbox, envMark(env), s.afterWayLocked(it, next.UnixNano())
	s.persistOrLog(it)
	shown := shownLocked(it)
	s.mu.Unlock()
	s.emitStatus(it.ID, shown)
}

// answered takes the DELIVERED status the device gave for env.
func (s *Service) answered(it *item, device [32]byte, env []byte, status uint32) {
	s.dlOut(it, "answer", "direct", statusName(status))
	switch status {
	case chatpb.StatusOK, chatpb.StatusDuplicate:
		s.set(it, StateDelivered, time.Time{})
	case chatpb.StatusNoSession:
		if !s.current(it, env) {
			return // about an envelope that is gone
		}
		// the recipient lost the session: start again with a fresh PQXDH
		s.report(it.To, device, ReasonRefused)
		s.mu.Lock()
		it.Env, it.ForceInit = nil, true
		s.resizeLocked(it)
		s.mu.Unlock()
		s.retry(it, StateWaiting)
	case chatpb.StatusTooLarge:
		s.fail(it, "too-large")
	default:
		if status == chatpb.StatusRefused {
			s.why(it, whyRefused)
			s.report(it.To, device, ReasonRefused)
			if s.current(it, env) {
				s.reseal(it)
			}
		}
		s.retry(it, s.keepState(it))
	}
}

// maxReseals bounds how often one item is sealed anew: each envelope takes a key of the sending chain, and the
// recipient follows a chain only so far past what it has opened.
const maxReseals = 8

// reseal drops the envelope of a refused letter or page, so that it is sealed anew when it goes again. Once the ratchet
// has moved on far enough the recipient no longer has the key of an envelope made before: sending the same bytes again
// would never open. The ID stays, so a recipient who did take it shows it once. An envelope that starts a session stays,
// as does what the node says of itself and of a call.
func (s *Service) reseal(it *item) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if it.Init || it.Control || it.Receipt || it.Recovery || it.Call || it.Resealed >= maxReseals {
		return
	}
	it.Env = nil
	it.Resealed++
	s.resizeLocked(it)
}

// current says whether the item still waits to be sent with this envelope.
func (s *Service) current(it *item, env []byte) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return it.active() && bytes.Equal(it.Env, env)
}

// sent takes the end of a DELIVER, the answer or what the error teaches, and reports whether there
// was an answer.
func (s *Service) sent(it *item, device [32]byte, env []byte, status uint32, err error) bool {
	if err != nil {
		s.dlOut(it, "no-answer", "direct", ErrorClass(err))
		if errors.Is(err, ErrKeyMismatch) {
			s.report(it.To, device, ReasonKeyMismatch)
		}
		return false
	}
	s.answered(it, device, env, status)
	return true
}

type answer struct {
	status uint32
	err    error
}

// race sends env both ways: over the open session at once, and to the mailbox when the session does
// not answer in DirectHedge, gives an error or is not there. It returns on the first success; what
// is still on the way ends by itself and counts when it succeeds (Wait waits for it).
func (s *Service) race(ctx context.Context, open OpenLink, it *item, to, device [32]byte, env []byte) {
	direct := make(chan answer, 1)
	s.dlOut(it, "sent", "direct", "open-session")
	s.tails.Add(1)
	go func() {
		defer s.tails.Done()
		r, err := (openCarrier{s, open}).Send(ctx, &Parcel{ID: it.ID, Account: to, Device: device, Envelope: env, it: it})
		direct <- answer{r.Status, err}
	}()
	hedge := time.NewTimer(s.hedge)
	defer hedge.Stop()

	var box chan bool // the deposit on its way, nil before it and after its answer
	deposited := false
	toBox := func() {
		if deposited {
			return
		}
		deposited, box = true, make(chan bool, 1)
		out := box
		s.tails.Add(1)
		go func() {
			defer s.tails.Done()
			out <- s.deposit(ctx, to, it, env, CallAfter)
		}()
	}
	s.mu.Lock()
	wayc := it.way // closed when a way to the account comes while this attempt is at work
	s.mu.Unlock()
	wayed := false
	pending := direct
	if it.letter() {
		toBox() // a letter lies in the mailbox whatever the session says
	}
	for pending != nil || !deposited || box != nil {
		select {
		case a := <-pending:
			pending = nil
			if s.sent(it, device, env, a.status, a.err) {
				return
			}
			toBox()
		case <-hedge.C:
			toBox()
		case ok := <-box:
			box = nil
			if !ok {
				if wayed {
					pending = nil // a way came that the open one may not be: the call has it
				}
				continue // the open way may still make it
			}
			if pending != nil {
				s.tails.Add(1)
				go func() {
					defer s.tails.Done()
					a := <-direct
					s.sent(it, device, env, a.status, a.err)
				}()
			}
			return
		case <-wayc:
			// A way to the account came (a session, a network back) while the open session says
			// nothing. With the letter not in the mailbox it is not waited for the DeliverTimeout
			// of a session whose path may be gone: the call goes at once.
			wayc, wayed = nil, true
			if deposited && box == nil {
				pending = nil
			}
		case <-ctx.Done():
			return
		}
	}
	// neither way took it: there is still the call, which makes a session where there is none or
	// where the one there is cannot be written to
	status, err := s.deliver(ctx, it, device, env)
	if s.sent(it, device, env, status, err) {
		return
	}
	s.retry(it, s.keepState(it))
}

// call is one letter in the mailbox its device is to be called for.
type call struct {
	it     *item
	device [32]byte
	env    []byte
}

// callBack calls the device for a letter that waits in the mailbox, apart from the passes: a call
// may take long, and the letters typed meanwhile do not wait for it. An account is called for one
// letter at a time, in the order they came due.
func (s *Service) callBack(ctx context.Context, it *item, device [32]byte, env []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	lane, running := s.lanes[it.To]
	for _, c := range lane {
		if c.it == it {
			return
		}
	}
	s.lanes[it.To] = append(lane, call{it, device, env})
	if !running {
		s.tails.Add(1)
		go s.runLane(ctx, it.To)
	}
}

func (s *Service) runLane(ctx context.Context, to [32]byte) {
	defer s.tails.Done()
	for {
		s.mu.Lock()
		lane := s.lanes[to]
		if len(lane) == 0 || ctx.Err() != nil {
			delete(s.lanes, to)
			s.mu.Unlock()
			return
		}
		c := lane[0]
		s.mu.Unlock()
		if s.current(c.it, c.env) {
			select {
			case s.calls <- struct{}{}:
				s.dlOut(c.it, "sent", "direct", "call")
				status, err := s.deliver(ctx, c.it, c.device, c.env)
				<-s.calls
				s.sent(c.it, c.device, c.env, status, err)
			case <-ctx.Done():
			}
		}
		s.mu.Lock()
		s.lanes[to] = s.lanes[to][1:]
		s.mu.Unlock()
	}
}
