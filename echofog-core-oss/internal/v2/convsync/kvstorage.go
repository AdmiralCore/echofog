package convsync

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"

	"github.com/dgraph-io/badger/v4"

	"github.com/echofog/echofog-core/internal/storage"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// scanAll bounds a whole-prefix scan of the adapter.
const scanAll = 1_000_000

// kvStorage lets the v1 conversation log (storage.Storage) work on a namespace of the v2 store, and
// blinds the identifiers in its keys (storage.Blinder, security.md 4.8). The store encrypts every
// value, so the log's sealed prefixes need no second layer.
type kvStorage struct {
	kv  store.KV
	ids *store.IDs
}

var (
	_ storage.Storage  = (*kvStorage)(nil)
	_ storage.Batcher  = (*kvStorage)(nil)
	_ storage.Salvager = (*kvStorage)(nil)
	_ storage.Blinder  = (*kvStorage)(nil)
)

func (s *kvStorage) Set(key, value []byte) error    { return s.kv.Put(key, value) }
func (s *kvStorage) Get(key []byte) ([]byte, error) { return s.kv.Get(key) }
func (s *kvStorage) Delete(key []byte) error        { return s.kv.Delete(key) }
func (s *kvStorage) Close()                         {}

// BatchLimit passes on what one transaction of the store takes.
func (s *kvStorage) BatchLimit() (int, int) {
	if l, ok := s.kv.(storage.BatchLimiter); ok {
		return l.BatchLimit()
	}
	return 0, 0
}

// ApplyBatch writes sets and deletes in one step when the store can (the log writes an event with its index and
// counters this way: a killed process must leave all of them or none). A store that cannot gets them one by one, in
// the order given.
func (s *kvStorage) ApplyBatch(sets []storage.Entry, deletes [][]byte) error {
	if b, ok := s.kv.(store.Batcher); ok {
		out := make([]store.Entry, len(sets))
		for i, e := range sets {
			out[i] = store.Entry{Key: e.Key, Value: e.Value}
		}
		err := b.ApplyBatch(out, deletes)
		if !errors.Is(err, badger.ErrTxnTooBig) {
			return err
		}
		// more than any transaction takes (a record with thousands of reactions on a phone): refusing it for good
		// would be worse than writing it one by one, in the order that is safe to run again
	}
	for _, e := range sets {
		if err := s.kv.Put(e.Key, e.Value); err != nil {
			return err
		}
	}
	for _, k := range deletes {
		if err := s.kv.Delete(k); err != nil {
			return err
		}
	}
	return nil
}

func (s *kvStorage) Exists(key []byte) bool {
	ok, err := s.kv.Has(key)
	return err == nil && ok
}

func (s *kvStorage) FindValues(prefix []byte, limit int) ([]storage.Entry, error) {
	return s.FindValuesSeek(prefix, nil, limit)
}

// Salvage lists what reads under prefix and names the keys of the values that do not.
func (s *kvStorage) Salvage(prefix []byte) (good []storage.Entry, damaged [][]byte, err error) {
	sv, ok := s.kv.(store.Salvager)
	if !ok {
		good, err = s.FindValuesSeek(prefix, nil, 0)
		return good, nil, err
	}
	var start []byte
	for {
		page, bad, err := sv.Salvage(prefix, start, store.MaxScanLimit)
		if err != nil {
			return nil, nil, err
		}
		for _, e := range page {
			good = append(good, storage.Entry{Key: e.Key, Value: e.Value})
		}
		damaged = append(damaged, bad...)
		if len(page)+len(bad) < store.MaxScanLimit {
			return good, damaged, nil
		}
		if len(page) > 0 {
			start = page[len(page)-1].Key
		}
		if len(bad) > 0 && bytes.Compare(bad[len(bad)-1], start) > 0 {
			start = bad[len(bad)-1]
		}
	}
}

// Damage passes on what the store has noticed.
func (s *kvStorage) Damage() (bool, uint64) {
	if d, ok := s.kv.(interface{ Damage() (bool, uint64) }); ok {
		return d.Damage()
	}
	return false, 0
}

// FindValuesSeek lists the records under prefix from start on, start included as the v1 store does
// (the store's own ScanFrom is exclusive); limit 0 means all of them. A damaged record is left out: one of them must
// not empty a chat (the log sets it right when it next looks, convlog mend).
func (s *kvStorage) FindValuesSeek(prefix, start []byte, limit int) ([]storage.Entry, error) {
	if limit <= 0 || limit > scanAll {
		limit = scanAll
	}
	var out []storage.Entry
	if start != nil && bytes.HasPrefix(start, prefix) {
		if v, err := s.kv.Get(start); err == nil {
			out = append(out, storage.Entry{Key: append([]byte(nil), start...), Value: v})
		}
	}
	for len(out) < limit {
		n := limit - len(out)
		if n > store.MaxScanLimit {
			n = store.MaxScanLimit
		}
		page, next, err := store.ScanReadable(s.kv, prefix, start, n)
		if err != nil {
			return nil, err
		}
		for _, e := range page {
			out = append(out, storage.Entry{Key: e.Key, Value: e.Value})
		}
		if next == nil {
			break
		}
		start = next
	}
	return out, nil
}

// BlindID blinds an identifier of the log (a conversation or an author).
func (s *kvStorage) BlindID(id string) string {
	b, err := s.ids.Blind(store.DomainPeer, []byte(id))
	if err != nil {
		return "closed" // the blinder is closed: never fall back to the raw id
	}
	return hex.EncodeToString(b[:])
}

func (s *kvStorage) BlindChat(chatID uint64) uint64 {
	b, err := s.ids.Blind(store.DomainChat, binary.BigEndian.AppendUint64(nil, chatID))
	if err != nil {
		return 0
	}
	return binary.BigEndian.Uint64(b[:8])
}
