package mailbox

// A letter is counted as long as its entry of the expiry index stands: the removal paths delete the
// blob and the entry and then take the letter out of the counters. When a counter cannot be
// written, the entries are put back, and the expiry pass counts the letters out later.

import (
	"errors"
	"time"

	"github.com/echofog/echofog-core/internal/v2/store"
)

// removal is the letters of one queue that are gone from the store and still counted.
type removal struct {
	queue   []byte
	public  bool
	entries []removedEntry
	bytes   int64
}

// removedEntry is the deleted index entry of a letter.
type removedEntry struct {
	key  []byte
	size int64
}

func (r *removal) add(key []byte, size int64) {
	r.entries = append(r.entries, removedEntry{key: key, size: size})
	r.bytes += size
}

// restoreEntries is how to put the index entries of r back.
func (s *Server) restoreEntries(r *removal) (undo undoLog) {
	for _, e := range r.entries {
		undo.add("expiry index", func() error { return s.cfg.Store.Put(e.key, expiryIndexValue(e.size)) })
	}
	return undo
}

// countOutLocked takes r out of the relay totals and, unless rec is nil (the queue is leaving), out
// of the queue record rec: out of both or of neither. The caller holds s.mu.
func (s *Server) countOutLocked(r *removal, rec *queueRecord, now time.Time) error {
	items := int64(len(r.entries))
	if items == 0 {
		return nil
	}
	undo := s.restoreEntries(r)
	if err := s.addTotalLocked(r.public, -items, -r.bytes); err != nil {
		return s.notCountedLocked(undo, items, err)
	}
	if rec == nil {
		return nil
	}
	undo.add("total counter", func() error { return s.addTotalLocked(r.public, items, r.bytes) })
	after := *rec
	s.subRecord(&after, items, r.bytes)
	if err := s.putQueueLocked(r.queue, after, now); err != nil {
		return s.notCountedLocked(undo, items, err)
	}
	*rec = after
	return nil
}

func (s *Server) notCountedLocked(undo undoLog, items int64, cause error) error {
	s.log.Warn("mailbox: removed letters not counted out yet; the expiry pass will", "items", items, "err", cause)
	return s.takeBackLocked(undo, cause)
}

// applyRemovalsLocked counts out what an expiry pass removed, queue by queue: a queue that fails
// does not leave the others counted.
func (s *Server) applyRemovalsLocked(removals []*removal, now time.Time) error {
	var errs []error
	for _, r := range removals {
		errs = append(errs, s.applyRemovalLocked(r, now))
	}
	return errors.Join(errs...)
}

// applyRemovalLocked counts out one queue of an expiry pass. A record that cannot be read or
// written back does not keep the letters in the index: they have expired, so every later request
// would meet them again and fail, for every queue. They leave the totals as those of a queue that
// is gone do; only a write that failed puts them back.
func (s *Server) applyRemovalLocked(r *removal, now time.Time) error {
	raw, err := s.cfg.Store.Get(queueKey(r.queue))
	var rec queueRecord
	if err == nil {
		rec, err = s.queueFrom(raw)
	}
	if err == nil && rec.noAuthKey() {
		err = ErrCorrupt
	}
	switch {
	case err == nil:
		return s.countOutLocked(r, &rec, now)
	case !errors.Is(err, store.ErrNotFound):
		s.log.Error("mailbox: a queue record cannot be used; its counters stay as they are", "err", err)
	}
	return s.countOutLocked(r, nil, now)
}

// reapLocked deletes one expired letter and notes it in gone.
func (s *Server) reapLocked(gone *removal, id []byte, expires, size int64) error {
	if err := s.cfg.Store.Delete(itemKey(gone.queue, id)); err != nil {
		return err
	}
	index := expiryKey(gone.queue, id, expires, gone.public)
	if err := s.cfg.Store.Delete(index); err != nil {
		// still counted: the expiry pass takes it out through the entry that stands
		s.log.Warn("mailbox: delete failed", "left", "expiry index of an expired item", "err", err)
		return nil
	}
	gone.add(index, size)
	return nil
}
