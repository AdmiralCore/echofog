package store

import "github.com/dgraph-io/badger/v4"

// Batcher is a namespace that writes several keys at once: all of them or none. It is an extension of KV that a
// caller with records that belong together (an event, its index and its counters) asks for, so that a process killed
// in between leaves either all of them or none.
type Batcher interface {
	ApplyBatch(sets []Entry, deletes [][]byte) error
}

var _ Batcher = (*namespace)(nil)

// ApplyBatch writes sets and then deletes in one transaction. A batch too large for one transaction is
// refused with badger.ErrTxnTooBig and nothing of it is written.
func (n *namespace) ApplyBatch(sets []Entry, deletes [][]byte) error {
	if !n.store.open() {
		return ErrClosed
	}
	defer n.store.mu.RUnlock()

	full := make([]Entry, len(sets))
	for i, e := range sets {
		k := n.fullKey(e.Key)
		sealed, err := n.store.sealValue(k, e.Value)
		if err != nil {
			return err
		}
		full[i] = Entry{Key: k, Value: sealed}
	}
	return n.store.db.Update(func(txn *badger.Txn) error {
		for _, e := range full {
			if err := txn.Set(e.Key, e.Value); err != nil {
				return err
			}
		}
		for _, k := range deletes {
			if err := txn.Delete(n.fullKey(k)); err != nil {
				return err
			}
		}
		return nil
	})
}
