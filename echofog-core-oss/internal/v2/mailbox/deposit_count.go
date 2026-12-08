package mailbox

import "time"

// countedDeposit is an item whose blob is written and whose limits are checked.
type countedDeposit struct {
	queue                 []byte
	id                    []byte
	size                  int64
	expires               int64 // the item's logical expiry, unix nanoseconds
	ttl                   time.Duration
	dedupeHash, dedupeKey []byte // nil on a private queue
}

// countLocked writes the indexes and the counters of d. When a write fails, those before it are
// taken back; the blob itself is dropUnkept's. The caller holds s.mu.
func (s *Server) countLocked(p Peer, rec queueRecord, d countedDeposit, now time.Time) error {
	var undo undoLog
	indexKey := expiryKey(d.queue, d.id, d.expires, rec.Public)
	if err := s.cfg.Store.Put(indexKey, expiryIndexValue(d.size)); err != nil {
		return err
	}
	undo.add("expiry index", func() error { return s.cfg.Store.Delete(indexKey) })

	before := rec
	rec.Count++
	rec.Bytes += d.size
	if err := s.putQueueLocked(d.queue, rec, now); err != nil {
		return s.takeBackLocked(undo, err)
	}
	undo.add("queue counter", func() error { return s.putQueueLocked(d.queue, before, now) })

	if err := s.addTotalLocked(rec.Public, 1, d.size); err != nil {
		return s.takeBackLocked(undo, err)
	}
	undo.add("total counter", func() error { return s.addTotalLocked(rec.Public, -1, -d.size) })

	if d.dedupeKey != nil {
		if err := s.rememberLocked(d, now, &undo); err != nil {
			return s.takeBackLocked(undo, err)
		}
	}
	if err := s.quotaAddLocked(now, p, 1, uint64(d.size)); err != nil {
		return s.takeBackLocked(undo, err)
	}
	return nil
}

// rememberLocked writes the dedupe memory of d and adds how to take it back to undo.
func (s *Server) rememberLocked(d countedDeposit, now time.Time, undo *undoLog) error {
	if err := s.makeRoomForDedupeLocked(now); err != nil {
		return err
	}
	if err := s.cfg.Store.PutTTL(d.dedupeKey, dedupeExpiry(d.expires), d.ttl); err != nil {
		return err
	}
	undo.add("dedupe memory", func() error { return s.cfg.Store.Delete(d.dedupeKey) })
	index := dedupeIndexKey(d.expires, d.dedupeHash)
	if err := s.cfg.Store.PutTTL(index, nil, d.ttl); err != nil {
		return err
	}
	undo.add("dedupe index", func() error { return s.cfg.Store.Delete(index) })
	if err := s.addDedupeCountLocked(1); err != nil {
		return err
	}
	undo.add("dedupe counter", func() error { return s.addDedupeCountLocked(-1) })
	return nil
}
