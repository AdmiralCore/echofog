package mailbox

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/echofog/echofog-core/internal/v2/store"
)

// ---- operations -----------------------------------------------------------------------------

// CreateQueue creates a queue and returns its expiry in Unix seconds. The queue belongs to the
// peer that created it; its auth key is the only credential for FETCH and ACK.
func (s *Server) CreateQueue(p Peer, m QueueCreate) (uint64, error) {
	if len(m.Queue) != QueueSize {
		return 0, ErrBadRequest
	}
	auth, err := normalizeAuthKey(m.AuthKey)
	if err != nil {
		return 0, ErrBadRequest
	}
	if m.TTL > MaxQueueDays {
		return 0, ErrBadRequest
	}
	ttl := s.lim.QueueTTL
	if m.TTL > 0 {
		ttl = time.Duration(m.TTL) * 24 * time.Hour
		if ttl > s.lim.QueueTTL {
			return 0, ErrBadRequest
		}
	}
	powBits := m.PowBits
	if m.Public {
		if powBits == 0 {
			powBits = DefaultPowBits
		}
		if powBits > MaxPowBits {
			return 0, ErrBadRequest
		}
	}

	if s.draining.Load() || !s.admit(p.SID) {
		return 0, ErrRefused
	}
	now := s.now()
	rec := queueRecord{
		Public:  m.Public,
		Kept:    m.Kept,
		PowBits: powBits,
		Created: now.Unix(),
		Expires: now.Add(ttl).Unix(),
	}
	copy(rec.legacyAuthKey[:], auth.Key())
	rec.Owner = s.owner(p.Node)

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.cfg.Store.Get(queueKey(m.Queue)); err == nil {
		return 0, ErrQueueExists
	} else if !errors.Is(err, store.ErrNotFound) {
		return 0, err
	}
	owner := s.opaque("mailbox-owner", p.Node[:])
	owned, err := s.cfg.Store.Scan(ownerPrefix(owner), s.lim.QueuesPerNode+1)
	if err != nil {
		return 0, err
	}
	if len(owned) >= s.lim.QueuesPerNode {
		return 0, ErrRefused
	}
	if err := s.putQueueLocked(m.Queue, rec, now); err != nil {
		return 0, err
	}
	remaining := time.Unix(rec.Expires, 0).Sub(now) + storeGrace
	if err := s.cfg.Store.PutTTL(ownerKey(owner, m.Queue), []byte{1}, remaining); err != nil {
		var undo undoLog
		undo.add("queue record", func() error { return s.cfg.Store.Delete(queueKey(m.Queue)) })
		undo.add("queue index", func() error {
			return s.cfg.Store.Delete(queueExpiryKey(m.Queue, rec.Expires*int64(time.Second), rec.Public))
		})
		return 0, s.takeBackLocked(undo, err)
	}
	return uint64(rec.Expires), nil
}

// Deposit stores one blob in a queue. It returns the DEPOSITED status and, when stored, the item
// id. A sender that is not the queue owner is external: it hears apart "no queue", "full" and a
// missing or bad proof (StatusBadPow), which only somebody who was given the queue ID can ask about,
// and nothing else (AD20, services.md 5.1). The owner is on the authenticated path; its bad proof is
// ErrPowInvalid (ERROR{0x100} in handler.go). A direct deposit into
// a public queue is deduplicated by the envelope, so one proof of work buys one slot (services.md 5.2).
func (s *Server) Deposit(p Peer, m Deposit) (uint32, []byte, error) {
	return s.deposit(p, m, nil)
}

// deposit checks a deposit and, with its blob written, counts it; without, it writes the blob and
// comes back.
func (s *Server) deposit(p Peer, m Deposit, w *writtenItem) (uint32, []byte, error) {
	if len(m.Queue) != QueueSize {
		return StatusUnknownQueue, nil, nil
	}
	if len(m.Blob) > s.lim.ItemMax {
		return StatusTooLarge, nil, nil
	}

	now := s.now()
	s.mu.Lock()
	if err := s.pruneExpiredLocked(now); err != nil {
		s.mu.Unlock()
		return 0, nil, err
	}
	rec, err := s.loadQueueLocked(m.Queue, now)
	if err != nil {
		s.mu.Unlock()
		if errors.Is(err, ErrUnknownQueue) {
			return StatusUnknownQueue, nil, nil
		}
		return 0, nil, err
	}
	// The owner is the node that created the queue. Everyone else (a first contact on a public
	// queue, or a sender hidden behind a forwarding relay) must not be able to tell the queue state.
	owner := s.owner(p.Node)
	external := !hmac.Equal(owner[:], rec.Owner[:])
	if s.cfg.Metered || rec.Kept && external {
		s.mu.Unlock()
		return StatusRefused, nil, nil
	}
	if rec.Public && !ValidPow(m.Queue, m.Blob, m.Pow, rec.PowBits) {
		s.mu.Unlock()
		if external {
			return StatusBadPow, nil, nil
		}
		if m.Pow == 0 {
			return StatusPowRequired, nil, nil
		}
		return 0, nil, ErrPowInvalid
	}

	// One blob, one slot: a repeat with valid work is answered stored without a second item for the
	// item's lifetime (services.md 5.2). The value is the logical expiry, so the store TTL is only a
	// backstop (AD19) and a test clock can move past it.
	var dedupeHash, dedupeKey []byte
	if rec.Public {
		dedupeHash = directDedupeHash(m.Queue, m.Blob)
		dedupeKey = directDedupeKey(dedupeHash)
		raw, err := s.cfg.Store.Get(dedupeKey)
		switch {
		case err == nil:
			if len(raw) == 8 {
				oldExpiry := int64(binary.BigEndian.Uint64(raw))
				if now.UnixNano() < oldExpiry {
					s.mu.Unlock()
					return StatusStored, nil, nil
				}
				// The memory outlived its item only as garbage: drop its index entry and its
				// share of the counter before the key is written again.
				if err := s.cfg.Store.Delete(dedupeIndexKey(oldExpiry, dedupeHash)); err != nil {
					s.mu.Unlock()
					return 0, nil, err
				}
				if err := s.addDedupeCountLocked(-1); err != nil {
					s.mu.Unlock()
					return 0, nil, err
				}
			}
		case !errors.Is(err, store.ErrNotFound):
			s.mu.Unlock()
			return 0, nil, err
		}
	}

	items, bytes := s.queueLimits(rec)
	if int(rec.Count)+1 > items || rec.Bytes+int64(len(m.Blob)) > bytes {
		s.mu.Unlock()
		return StatusFull, nil, nil
	}
	total, err := s.totalLocked(rec.Public)
	if err != nil {
		s.mu.Unlock()
		return 0, nil, err
	}
	if int(total.Items)+1 > s.lim.TotalItems || total.Bytes+uint64(len(m.Blob)) > uint64(s.lim.TotalBytes) {
		s.mu.Unlock()
		return StatusFull, nil, nil
	}
	if !s.trafficAllowsLocked(now, uint64(len(m.Blob))) {
		s.mu.Unlock()
		return StatusFull, nil, nil
	}
	if !s.quotaAllowsLocked(now, p, 1, uint64(len(m.Blob))) {
		s.mu.Unlock()
		return StatusRefused, nil, nil
	}

	itemStoreTTL := s.lim.ItemTTL + storeGrace
	if w == nil {
		w = &writtenItem{id: make([]byte, ItemSize), stored: now.UnixNano()}
		if _, err := io.ReadFull(s.rnd, w.id); err != nil {
			s.mu.Unlock()
			return 0, nil, err
		}
		key := itemKey(m.Queue, w.id)
		s.writing[string(key)] = struct{}{}
		s.mu.Unlock()
		defer s.dropUnkept(m.Queue, w)
		if err := s.cfg.Store.PutTTL(key, encodeItem(w.stored, m.Blob), itemStoreTTL); err != nil {
			return 0, nil, err
		}
		return s.deposit(p, m, w)
	}
	id := w.id
	err = s.countLocked(p, rec, countedDeposit{queue: m.Queue, id: id, size: int64(len(m.Blob)),
		expires: s.itemExpiry(w.stored), ttl: itemStoreTTL, dedupeHash: dedupeHash, dedupeKey: dedupeKey}, now)
	if err != nil {
		s.mu.Unlock()
		return 0, nil, err
	}
	s.trafficAddLocked(now, uint64(len(m.Blob)))
	w.kept = true
	delete(s.writing, string(itemKey(m.Queue, id)))
	s.mu.Unlock()

	s.notify(string(m.Queue))
	return StatusStored, id, nil
}

// Fetch returns up to m.Max unacknowledged items after m.After, waiting for a deposit for at most
// m.Wait seconds (services.md §5.3). more reports that another page exists.
func (s *Server) Fetch(ctx context.Context, p Peer, m Fetch) ([]Item, bool, error) {
	if len(m.Queue) != QueueSize {
		return nil, false, ErrBadRequest
	}
	if len(m.After) != 0 && len(m.After) != ItemSize {
		return nil, false, ErrBadRequest
	}
	key, err := s.authKeyOf(m.Queue)
	if err != nil {
		return nil, false, err
	}
	if err := VerifyAuth(key, m.Auth, OpFetch, p.SID, m.Queue, m.Req); err != nil {
		return nil, false, err
	}
	if !s.admit(p.SID) {
		return nil, false, ErrRefused
	}
	limit := int(m.Max)
	if limit == 0 {
		limit = defaultFetchMax
	}
	if limit > s.lim.FetchItems {
		limit = s.lim.FetchItems
	}
	wait := time.Duration(m.Wait) * time.Second
	if wait > s.lim.FetchWait {
		wait = s.lim.FetchWait
	}
	deadline := s.now().Add(wait)

	for {
		now := s.now()
		s.mu.Lock()
		if err := s.pruneExpiredLocked(now); err != nil {
			s.mu.Unlock()
			return nil, false, err
		}
		rec, err := s.loadQueueLocked(m.Queue, now)
		if err != nil {
			s.mu.Unlock()
			return nil, false, err
		}
		items, more, err := s.itemsLocked(m.Queue, rec, m.After, limit, now)
		s.mu.Unlock()
		if err != nil {
			return nil, false, err
		}
		if len(items) > 0 || wait <= 0 || !s.now().Before(deadline) {
			return items, more, nil
		}

		w, ok := s.addWaiter(string(m.Queue))
		if !ok {
			return items, more, nil
		}

		// Close the race between the scan above and registering the waiter: a deposit that
		// landed in between is visible here. The record is reloaded so that counters a
		// concurrent deposit advanced are not overwritten by the expiry housekeeping.
		now = s.now()
		s.mu.Lock()
		if err := s.pruneExpiredLocked(now); err != nil {
			s.mu.Unlock()
			s.removeWaiter(w)
			return nil, false, err
		}
		rec, err = s.loadQueueLocked(m.Queue, now)
		if err != nil {
			s.mu.Unlock()
			s.removeWaiter(w)
			return nil, false, err
		}
		items, more, err = s.itemsLocked(m.Queue, rec, m.After, limit, now)
		s.mu.Unlock()
		if err != nil || len(items) > 0 {
			s.removeWaiter(w)
			return items, more, err
		}

		remaining := deadline.Sub(s.now())
		if remaining <= 0 {
			s.removeWaiter(w)
			return nil, false, nil
		}
		if remaining > s.lim.FetchWait {
			remaining = s.lim.FetchWait
		}
		select {
		case <-w.ch:
		case <-s.aft(remaining):
		case <-ctx.Done():
			s.removeWaiter(w)
			return nil, false, ctx.Err()
		}
		s.removeWaiter(w)
	}
}

// Ack deletes the acknowledged items. Anything not acknowledged stays until its 7-day expiry
// (services.md §5.3). There is no answer frame for a successful ACK.
func (s *Server) Ack(p Peer, m Ack) error {
	if len(m.Queue) != QueueSize {
		return ErrBadRequest
	}
	key, err := s.authKeyOf(m.Queue)
	if err != nil {
		return err
	}
	if err := VerifyAuth(key, m.Auth, OpAck, p.SID, m.Queue, m.Req); err != nil {
		return err
	}
	if len(m.IDs) > MaxAckIDs {
		return ErrBadRequest
	}

	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.pruneExpiredLocked(now); err != nil {
		return err
	}
	rec, err := s.loadQueueLocked(m.Queue, now)
	if err != nil {
		return err
	}
	if owner := s.owner(p.Node); rec.Kept && !hmac.Equal(owner[:], rec.Owner[:]) {
		return ErrAuth
	}
	gone := &removal{queue: m.Queue, public: rec.Public}
	err = s.removeAckedLocked(m.IDs, rec, gone)
	return errors.Join(err, s.countOutLocked(gone, &rec, now))
}

// removeAckedLocked deletes the letters ids name and notes them in gone.
func (s *Server) removeAckedLocked(ids [][]byte, rec queueRecord, gone *removal) error {
	for _, id := range ids {
		if len(id) != ItemSize {
			return ErrBadRequest
		}
		raw, err := s.cfg.Store.Get(itemKey(gone.queue, id))
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		damaged := errors.Is(err, store.ErrValueDamaged)
		if err != nil && !damaged {
			return err
		}
		var stored int64
		if !damaged {
			stored, _, err = parseItemValue(raw)
		}
		if damaged || err != nil {
			if err := s.dropDamagedLocked(gone, id); err != nil {
				return err
			}
			continue
		}
		if err := s.cfg.Store.Delete(itemKey(gone.queue, id)); err != nil {
			return err
		}
		index := expiryKey(gone.queue, id, s.itemExpiry(stored), rec.Public)
		if err := s.cfg.Store.Delete(index); err != nil {
			return err // still counted: the entry stands
		}
		gone.add(index, itemBlobLen(raw))
	}
	return nil
}

// Forward handles the receiving half of a forwarded deposit (services.md §5.3). F addressed this
// node as M in relay; the sealed body is a DEPOSIT. Replays of the same sealed bytes are answered
// stored without a second copy for DedupeTTL.
func (s *Server) Forward(ctx context.Context, p Peer, m Forward) (uint32, error) {
	if !s.isSelf(m.Relay) {
		return s.forwardOn(ctx, p, m)
	}
	if s.cfg.Metered {
		return StatusRefused, nil
	}
	plain, err := OpenForward(s.hs, m.Sealed)
	if err != nil {
		return StatusRefused, nil
	}
	dep, err := ParseDeposit(plain)
	if err != nil {
		return StatusRefused, nil
	}

	sum := sha256.Sum256(m.Sealed)
	key := dedupeKey(sum[:])

	defer s.lockBody(string(key))()
	_, err = s.cfg.Store.Get(key)
	switch {
	case err == nil:
		return StatusStored, nil
	case !errors.Is(err, store.ErrNotFound):
		return 0, err
	}

	status, _, err := s.Deposit(p, dep)
	if err != nil {
		return status, err
	}
	if status == StatusStored {
		if err := s.cfg.Store.PutTTL(key, dep.Queue, s.lim.DedupeTTL); err != nil {
			return 0, err
		}
	}
	return status, nil
}

// isSelf reports whether a FORWARD names this relay: by node ID, or by device ID as hints do.
func (s *Server) isSelf(relay []byte) bool {
	if len(relay) != 32 {
		return false
	}
	if bytes.Equal(relay, s.cfg.Self[:]) {
		return true
	}
	return s.cfg.SelfDevice != ([32]byte{}) && bytes.Equal(relay, s.cfg.SelfDevice[:])
}

// Limits of the forwarding role (services.md 5.3).
const (
	// MaxDialsPerMinute is how many new connections F makes for one sender session in a minute.
	MaxDialsPerMinute = 10
	// ForwardTimeout is the time the sender gives a FORWARD (services.md 5.1).
	ForwardTimeout = 20 * time.Second
	// ForwardWait is the time F gives the next relay, short of the sender's, so that a silent one
	// is told to the sender as a refusal (services.md 5.3).
	ForwardWait = 15 * time.Second
)

// forwardOn is the role F: pass a FORWARD on to the mailbox relay it names. F cannot read the sealed
// deposit. The sender's quota per day (node ID and unit) is checked first and spent whatever M
// answers; a new connection costs one of ten dials a minute for the sender's session. The caller is
// the external sender, so what M answered goes back through ExternalStatus, and F's own
// relay-unreachable is refused (services.md 5.3).
func (s *Server) forwardOn(ctx context.Context, p Peer, m Forward) (uint32, error) {
	if s.cfg.Forwarder == nil || len(m.Relay) != 32 {
		return StatusRefused, nil
	}
	if s.cfg.Metered || s.draining.Load() {
		return StatusRefused, nil
	}
	now := s.now()
	connected := s.cfg.Forwarder.Connected(m.Relay)

	s.mu.Lock()
	if !s.trafficAllowsLocked(now, uint64(len(m.Sealed))) || !s.quotaAllowsLocked(now, p, 1, uint64(len(m.Sealed))) {
		s.mu.Unlock()
		return StatusRefused, nil
	}
	if !connected {
		for sid, ts := range s.dials {
			kept := ts[:0:0]
			for _, t := range ts {
				if now.Sub(t) < time.Minute {
					kept = append(kept, t)
				}
			}
			if len(kept) == 0 {
				delete(s.dials, sid)
			} else {
				s.dials[sid] = kept
			}
		}
		ts := s.dials[p.SID]
		if len(ts) >= MaxDialsPerMinute || (len(ts) == 0 && len(s.dials) >= MaxWaiters*16) {
			s.mu.Unlock()
			return StatusRefused, nil
		}
		s.dials[p.SID] = append(ts, now)
	}
	if err := s.quotaAddLocked(now, p, 1, uint64(len(m.Sealed))); err != nil {
		s.mu.Unlock()
		return 0, err
	}
	s.trafficAddLocked(now, uint64(len(m.Sealed)))
	s.mu.Unlock()

	fctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		st  uint32
		err error
	}
	done := make(chan result, 1)
	go func() {
		st, err := s.cfg.Forwarder.Forward(fctx, m)
		done <- result{st, err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			return StatusRefused, nil
		}
		return ExternalStatus(r.st), nil
	case <-s.aft(ForwardWait):
		cancel()
		s.log.Info("delivery: forward refused", "reason", "no answer of the next anchor", "relay", fmt.Sprintf("%x", m.Relay[:4]))
		return StatusRefused, nil
	case <-ctx.Done():
		return StatusRefused, nil
	}
}
