package mailbox

import (
	"encoding/binary"
	"errors"
	"time"

	"github.com/echofog/echofog-core/internal/v2/store"
)

// dedupeCountKey holds how many p/ memories exist. It is updated under s.mu together with the index,
// so the relay never has to count the keys for every deposit.
var dedupeCountKey = []byte("pd/count")

// dedupeCountLocked returns the number of p/ memories. The caller holds s.mu.
func (s *Server) dedupeCountLocked() (int64, error) {
	raw, err := s.cfg.Store.Get(dedupeCountKey)
	if errors.Is(err, store.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if len(raw) != 8 {
		return 0, ErrCorrupt
	}
	return int64(binary.BigEndian.Uint64(raw)), nil
}

// addDedupeCountLocked moves the counter by delta; it never goes below zero. The caller holds s.mu.
func (s *Server) addDedupeCountLocked(delta int64) error {
	n, err := s.dedupeCountLocked()
	if err != nil {
		return err
	}
	n = max(n+delta, 0)
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, uint64(n))
	return s.cfg.Store.Put(dedupeCountKey, b)
}

// makeRoomForDedupeLocked enforces Limits.DedupeItems: expired memories go first, then the ones
// closest to their expiry. The counter is reconciled with the index when it outlived its keys (the
// store TTL is a backstop). The caller holds s.mu.
func (s *Server) makeRoomForDedupeLocked(now time.Time) error {
	limit := int64(s.lim.DedupeItems)
	if limit <= 0 {
		return nil
	}
	n, err := s.dedupeCountLocked()
	if err != nil {
		return err
	}
	if n < limit {
		return nil
	}

	var (
		cursor  []byte
		removed int64
	)
	flush := func() error {
		if removed == 0 {
			return nil
		}
		err := s.addDedupeCountLocked(-removed)
		removed = 0
		return err
	}
	nowNanos := now.UnixNano()
	for {
		entries, err := s.cfg.Store.ScanFrom([]byte(dedupeIndexPrefix), cursor, pruneBatch)
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			// The counter is larger than the index: trust the index and start from zero.
			return s.addDedupeCountLocked(-n)
		}
		for _, e := range entries {
			expires, hash, err := parseDedupeIndexKey(e.Key)
			if err != nil {
				return err
			}
			if expires > nowNanos && n < limit {
				return flush()
			}
			if err := s.cfg.Store.Delete(e.Key); err != nil {
				return err
			}
			if err := s.cfg.Store.Delete(directDedupeKey(hash)); err != nil {
				return err
			}
			n--
			removed++
			cursor = append(cursor[:0], e.Key...)
		}
		if err := flush(); err != nil {
			return err
		}
		if n < limit {
			return nil
		}
	}
}

// pruneExpiredLocked walks the expiry index from the oldest entry and releases every item whose
// logical lifetime has passed. It stops at the first live entry, and with nothing expired reads that
// entry alone: every request comes through here and every entry read is decrypted. The caller holds
// s.mu.
func (s *Server) pruneExpiredLocked(now time.Time) error {
	nowNanos := now.UnixNano()
	oldest, err := s.page([]byte(expiryIndexPrefix), nil, 1)
	if err != nil || len(oldest) == 0 {
		return err
	}
	if expires, _, _, _, _, err := parseExpiryKey(oldest[0].Key); err == nil && expires > nowNanos {
		return nil
	}
	var cursor []byte
	for {
		entries, err := s.page([]byte(expiryIndexPrefix), cursor, pruneBatch)
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			return nil
		}
		var (
			gone expiredBatch
			live bool
		)
		// stop ends the pass on an error: what it removed is still counted out
		stop := func(err error) error { return errors.Join(err, s.applyRemovalsLocked(gone.queues, now)) }
		for _, e := range entries {
			expires, public, isQueue, q, id, err := parseExpiryKey(e.Key)
			if err != nil {
				s.log.Warn("mailbox: a damaged expiry index entry dropped", "reason", "its key names no letter")
				s.drop("a damaged expiry index entry", e.Key)
				cursor = append(cursor[:0], e.Key...)
				continue
			}
			if expires > nowNanos {
				live = true
				break
			}
			if isQueue {
				if err := s.applyRemovalsLocked(gone.queues, now); err != nil {
					return err
				}
				gone = expiredBatch{}
				if err := s.expireQueueEntryLocked(q, expires, e.Key, now); err != nil {
					return err
				}
				cursor = append(cursor[:0], e.Key...)
				continue
			}
			if err := s.removeExpiredLocked(&gone, e.Key, q, id, public); err != nil {
				return stop(err)
			}
			cursor = append(cursor[:0], e.Key...)
		}
		if err := s.applyRemovalsLocked(gone.queues, now); err != nil {
			return err
		}
		if live || len(entries) < pruneBatch {
			return nil
		}
	}
}

// expireQueueEntryLocked processes one queue entry of the index: the queue leaves with its items
// and their share of the counters. An entry that no longer matches the record is stale and is
// only dropped.
func (s *Server) expireQueueEntryLocked(q []byte, expires int64, indexKey []byte, now time.Time) error {
	raw, err := s.cfg.Store.Get(queueKey(q))
	switch {
	case errors.Is(err, store.ErrNotFound):
		return s.cfg.Store.Delete(indexKey)
	case err != nil && !errors.Is(err, store.ErrValueDamaged):
		s.log.Warn("mailbox: read failed; a queue waits for the next pass", "queue", queueTag(q), "err", err)
		return nil
	}
	var rec queueRecord
	if err == nil {
		rec, err = s.queueFrom(raw)
	}
	if err != nil {
		// the entry would stop every request; the letters have their own, the record its store TTL
		s.log.Error("mailbox: a damaged queue record; the queue is left to the store", "queue", queueTag(q), "err", err)
		return s.cfg.Store.Delete(indexKey)
	}
	if rec.Expires*int64(time.Second) != expires {
		return s.cfg.Store.Delete(indexKey)
	}
	err = s.expireQueueLocked(q, rec, now)
	if errors.Is(err, errNotRead) {
		s.log.Warn("mailbox: read failed; a queue waits for the next pass", "queue", queueTag(q), "err", err)
		return nil
	}
	return err
}
