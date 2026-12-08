package mailbox

// Every request passes through the expiry pass, so an error there is an error for everybody. A
// record whose value does not open or makes no sense is dropped, and its letter counted out. A read
// that failed drops nothing: it is said, its queue waits, and a later pass tries again.

import (
	"bytes"
	"errors"
	"fmt"
	"slices"

	"github.com/echofog/echofog-core/internal/v2/store"
)

// errNotRead marks a read that failed inside the removal of a queue.
var errNotRead = errors.New("mailbox: read failed")

// scanned is a record of a page; damaged says its value does not open.
type scanned struct {
	store.Entry
	damaged bool
}

// page is Store.ScanFrom that names the records whose value does not open instead of failing on
// one. A page shorter than limit is the last.
func (s *Server) page(prefix, start []byte, limit int) ([]scanned, error) {
	var (
		entries []store.Entry
		damaged [][]byte
		err     error
	)
	if sv, ok := s.cfg.Store.(store.Salvager); ok {
		entries, damaged, err = sv.Salvage(prefix, start, limit)
	} else {
		entries, err = s.cfg.Store.ScanFrom(prefix, start, limit)
	}
	if err != nil {
		return nil, err
	}
	out := make([]scanned, 0, len(entries)+len(damaged))
	for _, e := range entries {
		out = append(out, scanned{Entry: e})
	}
	for _, key := range damaged {
		out = append(out, scanned{Entry: store.Entry{Key: key}, damaged: true})
	}
	slices.SortFunc(out, func(a, b scanned) int { return bytes.Compare(a.Key, b.Key) })
	return out, nil
}

// queueTag names a queue in the log. The whole ID lets anybody deposit, so only its start is said.
func queueTag(q []byte) string { return fmt.Sprintf("%x", q[:min(len(q), 4)]) }

// dropDamagedLocked deletes a letter that cannot be read and notes it in gone through its index
// entry, which alone still says how long it is. The caller holds s.mu.
func (s *Server) dropDamagedLocked(gone *removal, id []byte) error {
	index, size, err := s.indexEntryOfLocked(gone.queue, id)
	if err != nil {
		return err
	}
	s.log.Warn("mailbox: a damaged letter dropped", "queue", queueTag(gone.queue))
	if err := s.cfg.Store.Delete(itemKey(gone.queue, id)); err != nil {
		return err
	}
	if index == nil {
		return nil // no entry, nothing counted
	}
	if err := s.cfg.Store.Delete(index); err != nil {
		s.log.Warn("mailbox: delete failed", "left", "expiry index of a damaged letter", "err", err)
		return nil
	}
	gone.add(index, size)
	return nil
}

// indexEntryOfLocked finds the expiry entry of a letter whose time of arrival is lost with its
// value. It walks the whole index: only damage comes here.
func (s *Server) indexEntryOfLocked(q, id []byte) (key []byte, size int64, err error) {
	var cursor []byte
	for {
		entries, err := s.page([]byte(expiryIndexPrefix), cursor, pruneBatch)
		if err != nil {
			return nil, 0, fmt.Errorf("%w: the expiry index: %w", errNotRead, err)
		}
		for _, e := range entries {
			cursor = e.Key
			_, _, isQueue, entryQueue, entryID, err := parseExpiryKey(e.Key)
			if err != nil || isQueue || !bytes.Equal(entryQueue, q) || !bytes.Equal(entryID, id) {
				continue
			}
			size, err := parseExpiryIndexValue(e.Value)
			if err != nil {
				size = 0 // both records are damaged: the bytes stay counted, the item does not
			}
			return e.Key, size, nil
		}
		if len(entries) < pruneBatch {
			return nil, 0, nil
		}
	}
}

// expiredSizeLocked is the length the index entry key gives its letter. A damaged entry takes it
// from the letter. ok is false when there is nothing to do now: no entry, or a read that failed.
func (s *Server) expiredSizeLocked(key, q, id []byte) (size int64, ok bool) {
	raw, err := s.cfg.Store.Get(key)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return 0, false
	case err == nil:
		if size, err = parseExpiryIndexValue(raw); err == nil {
			return size, true
		}
	case !errors.Is(err, store.ErrValueDamaged):
		s.log.Warn("mailbox: read failed; a letter waits for the next pass", "queue", queueTag(q), "err", err)
		return 0, false
	}
	s.log.Warn("mailbox: a damaged expiry index entry dropped", "queue", queueTag(q))
	if letter, err := s.cfg.Store.Get(itemKey(q, id)); err == nil {
		return itemBlobLen(letter), true
	}
	return 0, true
}
