package chat

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"slices"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
)

// PeerAddresses is where an account receives mail while it is away.
type PeerAddresses struct {
	// Private are its private queues, one on each anchor, the first anchor first (at most two).
	Private []MailTarget
	// Recovery are its long-lived queues for "send me your current address".
	Recovery []MailTarget
}

// Addresses says where an account receives mail while away.
type Addresses interface {
	Addresses(peer [32]byte) PeerAddresses
}

// QueueMail is a Mail that deposits into a queue the caller names.
type QueueMail interface {
	Mail
	DepositTo(ctx context.Context, t MailTarget, envelope []byte) error
}

// Reacher looks for a newer address of an account in the spaces shared with it.
type Reacher interface {
	Reach(ctx context.Context, peer [32]byte)
}

var (
	// ErrNoQueue is a mailbox relay that does not know the queue.
	ErrNoQueue = errors.New("chat: the mailbox relay does not know the queue")
	// ErrQueueFull is a queue that takes no more for now: the address stands.
	ErrQueueFull = errors.New("chat: the queue is full")
)

const (
	// SecondAnchorAfter is how long a letter lies on the first anchor with no receipt before the
	// same bytes go to the second.
	SecondAnchorAfter = 45 * time.Second
	// DepositEvery is how often the same bytes are deposited again until the receipt comes; the
	// relay drops a copy it still has.
	DepositEvery = 24 * time.Hour
	// askEvery is how often the recovery queue of an account is asked for its address while nothing
	// is heard of it; askPerDay bounds the requests of a day whatever is heard.
	askEvery  = 10 * time.Minute
	askPerDay = 20
	// maxAnchors is how many private queues of an account are written to.
	maxAnchors = 2
)

// What an anchor that should have a letter did not take is brought to it later (hinted.go).
const hintFirst = SecondAnchorAfter

var maxOwedPerAccount, maxOwed = 64, 1024

// Reasons of the last failure of an outgoing message (Detail).
const (
	whyNotFound  = "the recipient was not found"
	whyNoAddress = "no mailbox address of the recipient"
	whyRefused   = "the recipient refused it"
	whyTooLarge  = "the message is too large"
	whyStale     = "the address of the recipient is stale"
	whyFull      = "the mailbox of the recipient is unavailable"
)

// directoryAddresses is the Addresses over a MailDirectory: the one queue a contact announced.
type directoryAddresses struct{ d MailDirectory }

func (a directoryAddresses) Addresses(peer [32]byte) PeerAddresses {
	if t, ok := a.d.Get(peer); ok {
		return PeerAddresses{Private: []MailTarget{t}}
	}
	return PeerAddresses{}
}

// queues is how letters reach named queues; ok is false when the Mail of this service only takes an
// account.
func (s *Service) queues() (QueueMail, Addresses, bool) {
	m, ok := s.cfg.Mail.(QueueMail)
	if !ok {
		return nil, nil, false
	}
	if s.cfg.Addresses != nil {
		return m, s.cfg.Addresses, true
	}
	if s.cfg.MailDir == nil {
		return nil, nil, false
	}
	return m, directoryAddresses{s.cfg.MailDir}, true
}

// live is the queues that have not ended, at most maxAnchors.
func live(l []MailTarget, now time.Time) []MailTarget {
	var out []MailTarget
	for _, t := range l {
		if now.Before(t.NotAfter) && len(out) < maxAnchors {
			out = append(out, t)
		}
	}
	return out
}

func addressMark(l []MailTarget) []byte {
	h := sha256.New()
	for _, t := range l {
		h.Write(t.Relay[:])
		h.Write(t.Queue[:])
	}
	return h.Sum(nil)[:8]
}

// post deposits env where it is due in the queues of the account: on the first anchor that takes it
// when the letter or the address is new and once a day after, on the second when SecondAnchorAfter
// passed without a receipt. It reports whether these bytes lie in a queue.
func (s *Service) post(ctx context.Context, qm QueueMail, book Addresses, it *item, to [32]byte, env []byte) bool {
	all := addressesFor(book, it, to)
	now := s.cfg.Now()
	s.mu.Lock()
	targets := live(all.Private, now)
	if it.Recovery {
		targets = live(all.Recovery, now)
	}
	if mark := addressMark(targets); !bytes.Equal(it.Addr, mark) {
		it.Addr, it.Gone, it.Posted, it.Owed = mark, nil, 0, nil
	}
	since := now.Sub(time.Unix(0, it.Posted))
	fresh := it.Posted == 0 || !bytes.Equal(it.Boxed, envMark(env)) || since >= DepositEvery
	second := !fresh && !it.Second && len(targets) > 1 && since >= SecondAnchorAfter
	gone := slices.Clone(it.Gone)
	switch {
	case second && it.letter():
		// the letter lies on the first anchor: the others are owed it, and nothing waits for them
		it.Second, second = true, false
		s.oweLocked(it, targets[1:], gone, now)
		it.OwedAt = now.UnixNano()
		s.persistOrLog(it)
	case second && s.pausedLocked(targets[1]):
		it.Second, second = true, false
		s.persistOrLog(it)
	}
	var order []int
	var away []int // refused a moment ago: not waited for while another anchor is there
	for i, t := range targets {
		if second && i == 0 || slices.Contains(gone, t.Queue) {
			continue
		}
		if !it.Call && s.pausedLocked(t) {
			away = append(away, i)
			continue
		}
		order = append(order, i)
	}
	if len(order) == 0 {
		order, away = away, nil
	}
	s.mu.Unlock()
	if !fresh && !second {
		s.bringOwed(ctx, qm, it, targets)
		return true
	}
	stored, why := -1, whyNoAddress
	// every mailbox asked has refused it; with one left unasked it is not said of them all
	full := len(order) > 0 && len(away) == 0
	if it.Call || len(order) < 2 {
		for _, i := range order {
			t := targets[i]
			dctx, cancel, err := s.inTime(ctx, it)
			if err == nil {
				err = s.dlDeposit(it, qm.DepositTo(dctx, t, env))
			}
			cancel()
			if err == nil {
				s.dlOut(it, "mailbox", "mailbox", "deposited")
				if stored < 0 {
					stored = i
				}
				if it.Call {
					continue // a call goes to every anchor at once
				}
				break
			}
			if errors.Is(err, ErrNoQueue) {
				gone = append(gone, t.Queue)
			}
			full = full && refusal(err)
			why = err.Error()
		}
	} else {
		var refused bool
		stored, why, gone, refused = s.depositHedged(ctx, qm, it, targets, order, env, gone)
		full = full && refused
	}
	allGone := len(targets) > 0
	for _, t := range targets {
		allGone = allGone && slices.Contains(gone, t.Queue)
	}
	s.mu.Lock()
	it.Gone = gone
	// a letter told as stale that lies in a queue again; one that was elsewhere is told when it moves
	cleared := stored >= 0 && it.Stale && it.State == StateMailbox && it.active()
	// a call is not kept for later, and a letter that lies in a mailbox is not undelivered by a repeat
	told := false
	switch {
	case stored < 0:
		it.Full = full && !it.Call && !it.Stale && it.State != StateMailbox
		told = it.Full && !it.toldFull && it.active()
		it.toldFull = it.Full
		it.Why = why
		if it.Full {
			it.Why = whyFull
		}
		if it.Stale {
			it.Why = whyStale
		}
		if second && !allGone {
			s.refusedLocked(targets[1])
		}
	case fresh:
		it.Full = false
		s.tookLocked(targets[stored])
		for _, i := range order {
			if i < stored && !slices.Contains(gone, targets[i].Queue) {
				s.refusedLocked(targets[i]) // failed, or silent for DepositHedge
			}
		}
		it.Posted, it.Second, it.Boxed = now.UnixNano(), stored > 0 || it.Call, envMark(env)
		it.Stale, it.Why = false, ""
		s.oweLocked(it, targets[:stored], gone, now)
	default:
		it.Full = false
		it.Second = true
		it.Stale, it.Why = false, ""
	}
	if it.active() && s.items[it.ID] == it {
		s.persistOrLog(it)
	}
	recovery := it.Recovery
	s.mu.Unlock()
	if cleared {
		s.emitStatus(it.ID, StateMailbox)
	}
	if told {
		s.emitStatus(it.ID, StateStale)
	}
	if allGone && !recovery {
		s.markStale(to) // whether or not the address may be asked for now
		s.recover(ctx, all, to, true)
	}
	return stored >= 0 || second
}

// DepositHedge is how long the first anchor has to answer before the next one is tried beside it. A
// forwarding relay that cannot reach an anchor gives up only after 15 s (mailbox.ForwardWait); a
// letter that waits for that is late by all of it, and the same bytes in two queues cost nothing: the
// receiver takes the second copy as a duplicate.
var DepositHedge = 2 * time.Second

// depositHedged deposits env in the first of order and, when it has not answered in DepositHedge or
// has failed, in the next beside it, until one is stored. It returns the index of the first stored
// target (-1 when none), the last reason of failure and gone with the queues that are no more.
func (s *Service) depositHedged(ctx context.Context, qm QueueMail, it *item, targets []MailTarget, order []int, env []byte, gone [][16]byte) (int, string, [][16]byte, bool) {
	type result struct {
		i   int
		err error
	}
	hctx, stop := context.WithCancel(ctx)
	defer stop()
	results := make(chan result, len(order))
	launch := func(i int) {
		go func() {
			dctx, cancel, err := s.inTime(hctx, it)
			defer cancel()
			if err == nil {
				err = s.dlDeposit(it, qm.DepositTo(dctx, targets[i], env))
			}
			results <- result{i, err}
		}()
	}
	why := whyNoAddress
	full := true
	next, pending := 1, 1
	launch(order[0])
	hedge := time.NewTimer(DepositHedge)
	defer hedge.Stop()
	for pending > 0 {
		select {
		case r := <-results:
			pending--
			if r.err == nil {
				s.dlOut(it, "mailbox", "mailbox", "deposited")
				return r.i, why, gone, false
			}
			if errors.Is(r.err, ErrNoQueue) {
				gone = append(gone, targets[r.i].Queue)
			}
			full = full && refusal(r.err)
			why = r.err.Error()
			if next < len(order) {
				launch(order[next])
				next++
				pending++
			}
		case <-hedge.C:
			if next < len(order) {
				launch(order[next])
				next++
				pending++
			}
		}
	}
	return -1, why, gone, full
}

// nextDue is when a letter that lies in a queue is looked at next: after pause, or sooner when a
// deposit is due before.
func (s *Service) nextDue(it *item, pause time.Duration) time.Time {
	now := s.cfg.Now()
	next := now.Add(pause)
	s.mu.Lock()
	defer s.mu.Unlock()
	if it.Posted == 0 {
		return next
	}
	posted := time.Unix(0, it.Posted)
	due := []time.Time{posted.Add(DepositEvery)}
	if !it.Second {
		due = append(due, posted.Add(SecondAnchorAfter))
	}
	if len(it.Owed) > 0 {
		due = append(due, time.Unix(0, it.OwedAt))
	}
	for _, t := range due {
		if t.After(now) && t.Before(next) {
			next = t
		}
	}
	return next
}

// asking is what was asked of the recovery queue of an account.
type asking struct {
	at    []time.Time // the requests of the last day, the oldest first
	mark  []byte      // the mark of the private queues known at the last one
	heard bool        // a letter of the account came since
}

// heard notes a letter of an account: it is there, so its address may be asked for at once.
func (s *Service) heard(from [32]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.asked[from]; a != nil {
		a.heard = true
	}
}

// mayAskLocked counts a request for the address of to, or says that none may be made now: one in
// askEvery and askPerDay a day. With early the pause ends as soon as a letter of the account or
// another address of it came after the last request. s.mu is held.
func (s *Service) mayAskLocked(to [32]byte, mark []byte, early bool) bool {
	now := s.cfg.Now()
	a := s.asked[to]
	if a == nil {
		if len(s.asked) >= maxTrackedDevices {
			clear(s.asked) // full: it costs a few more requests each
		}
		a = &asking{}
		s.asked[to] = a
	}
	a.at = slices.DeleteFunc(a.at, func(t time.Time) bool { return now.Sub(t) >= 24*time.Hour })
	if n := len(a.at); n > 0 {
		freed := early && (a.heard || !bytes.Equal(a.mark, mark))
		if n >= askPerDay || !freed && now.Sub(a.at[n-1]) < askEvery {
			return false
		}
	}
	a.at, a.mark, a.heard = append(a.at, now), mark, false
	return true
}

// recover is what follows when no private queue of an account is known to its relay any more: its
// recovery queue is asked for the address, and with none the shared spaces are. early lets what was
// heard of the account since the last request end the pause before the next.
func (s *Service) recover(ctx context.Context, all PeerAddresses, to [32]byte, early bool) {
	if len(live(all.Recovery, s.cfg.Now())) == 0 {
		s.lost(ctx, to)
		return
	}
	s.mu.Lock()
	if !s.mayAskLocked(to, addressMark(all.Private), early) {
		s.mu.Unlock()
		return
	}
	// A session the account has not confirmed may be one it never had: the request, which cannot
	// count on the letter that started it, then starts its own.
	unconfirmed := false
	for _, it := range s.items {
		unconfirmed = unconfirmed || it.To == to && it.Init && it.active()
	}
	s.mu.Unlock()
	if _, err := s.put(to, addressRequest(), unconfirmed, true, false); err != nil {
		s.mu.Lock()
		if a := s.asked[to]; a != nil && len(a.at) > 0 {
			a.at, a.heard = a.at[:len(a.at)-1], true // not queued: the next failure asks again
		}
		s.mu.Unlock()
	}
}

// ask puts the request for an address into the recovery queue: it goes no other way.
func (s *Service) ask(ctx context.Context, it *item, to [32]byte, env []byte) {
	qm, book, ok := s.queues()
	if !ok {
		s.set(it, StateFailed, time.Time{})
		return
	}
	if s.post(ctx, qm, book, it, to, env) {
		s.set(it, StateDelivered, time.Time{}) // the answer is the address; nothing confirms the request
		return
	}
	targets := live(book.Addresses(to).Recovery, s.cfg.Now())
	s.mu.Lock()
	allGone := true
	for _, t := range targets {
		allGone = allGone && slices.Contains(it.Gone, t.Queue)
	}
	s.mu.Unlock()
	if allGone {
		s.set(it, StateFailed, time.Time{})
		s.lost(ctx, to)
		return
	}
	s.retry(it, StateWaiting)
}

// lost is what follows when the recovery queue is gone too: the shared spaces are asked for a newer
// address.
func (s *Service) lost(ctx context.Context, to [32]byte) {
	if r := s.reacher(); r != nil {
		r.Reach(ctx, to)
	}
	s.markStale(to)
}

// markStale marks the letters of an account none of whose private queues is known: until another
// address is learnt theirs is stale.
func (s *Service) markStale(to [32]byte) {
	var told [][16]byte
	s.mu.Lock()
	for _, it := range s.items {
		if it.To == to && it.active() && !it.Control && !it.Stale {
			it.Stale, it.Why = true, whyStale
			s.persistOrLog(it)
			told = append(told, it.ID)
		}
	}
	s.mu.Unlock()
	for _, id := range told {
		s.emitStatus(id, StateStale)
	}
}

// why records the reason of the last failure of a message.
func (s *Service) why(it *item, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if it.Stale || it.Full || it.Why == reason {
		return
	}
	it.Why = reason
	if it.active() && s.items[it.ID] == it {
		s.persistOrLog(it)
	}
}

// shownLocked is the state of an item as it is told outside. s.mu is held.
func shownLocked(it *item) State {
	if it.Fam {
		return StateDelivered // another device of the account has it; this envelope goes on to its own
	}
	if (it.Stale || it.Full) && it.active() {
		return StateStale
	}
	return it.State
}

// Detail is Status with the reason of the last failure.
func (s *Service) Detail(id [16]byte) (State, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[id]
	if !ok {
		return 0, "", false
	}
	return shownLocked(it), it.Why, true
}

// addressRequest asks a contact for its current address; the answer is a message with an intro.
func addressRequest() *chatpb.PersonalMessageProto {
	nonce := make([]byte, 8)
	_, _ = rand.Read(nonce) // crypto/rand does not fail
	return &chatpb.PersonalMessageProto{Control: &chatpb.Control{Kind: &chatpb.Control_AddressRequest{AddressRequest: &chatpb.AddressRequest{Nonce: nonce}}}}
}

// MailDeviceKey is the key under which a MailDirectory keeps the queue a device of an account
// announced, beside the one under the account (MULTIDEVICE-4).
func MailDeviceKey(node, device [32]byte) [32]byte {
	h := sha256.New()
	h.Write([]byte("echofog/chat/maildev|"))
	h.Write(node[:])
	h.Write(device[:])
	return [32]byte(h.Sum(nil))
}

// DeviceAddresses is an Addresses that knows the queues of one device of an account. ok is false when
// it has none for the device.
type DeviceAddresses interface {
	AddressesOf(peer, device [32]byte) (PeerAddresses, bool)
}

// AddressesOf implements DeviceAddresses: the queue the device announced.
func (a directoryAddresses) AddressesOf(peer, device [32]byte) (PeerAddresses, bool) {
	if t, ok := a.d.Get(MailDeviceKey(peer, device)); ok {
		return PeerAddresses{Private: []MailTarget{t}}, true
	}
	return PeerAddresses{}, false
}

// maxFanout is how many devices of one account a message is sealed for.
const maxFanout = 4

// addressesFor is where the envelope of an item lies: the queues of its device when the book knows
// them; a device of a several-device account that has none is given none, not the queue of another.
func addressesFor(book Addresses, it *item, to [32]byte) PeerAddresses {
	if da, ok := book.(DeviceAddresses); ok && it.Device != ([32]byte{}) {
		if pa, ok := da.AddressesOf(to, it.Device); ok {
			if len(pa.Recovery) == 0 {
				pa.Recovery = book.Addresses(to).Recovery
			}
			return pa
		}
	}
	if it.Pin || it.Multi {
		// the queue of the account may be that of any of its devices: the envelope waits for its own
		return PeerAddresses{Recovery: book.Addresses(to).Recovery}
	}
	return book.Addresses(to)
}

// refusal says that a mailbox, or the relay on the way to it, answered and would not take the item. The
// wire does not tell the reasons apart, so they are one.
func refusal(err error) bool {
	if errors.Is(err, ErrSingleHopHeld) {
		return false // a forwarder did not take it: the mailbox has not been asked directly
	}
	return errors.Is(err, ErrQueueFull) || errors.Is(err, mailbox.ErrRefused)
}
