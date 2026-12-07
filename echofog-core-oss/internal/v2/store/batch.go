package store

import "github.com/dgraph-io/badger/v4"

// Batcher is a namespace that writes several keys at once: all of them or none. It is an extension of KV that a
// caller with records that belong together (an event, its index and its counters) asks for, so that a process killed
// in between leaves either all of them or none.
type Batcher interface {
	ApplyBatch(sets []Entry, deletes [][]byte) error
}

var _ Batcher = (*namespace)(nil)

// BatchLimit is what a caller should put into one batch of this namespace: half of what badger takes in one
// transaction (15 % of the memtable, so it is small on a phone), to leave room for the keys' prefix, the sealing
// and badger's own bookkeeping.
func (n *namespace) BatchLimit() (bytes, entries int) {
	if !n.store.open() {
		return 0, 0
	}
	defer n.store.mu.RUnlock()
	return int(n.store.db.MaxBatchSize() / 2), int(n.store.db.MaxBatchCount() / 2)
}

// ApplyBatch writes sets and then deletes in one transaction. A batch too large for one transaction is
// refused with badger.ErrTxnTooBig and nothing of it is written.
func (n *namespace) ApplyBatch(sets []Entry, deletes [][]byte) error {
	if !n.store.open() {
		return ErrClosed
	}
	defer n.store.mu.RUnlock()

	if len(sets) > 0 { // deletes alone make room
		if err := n.store.space.room(n.store.dir); err != nil {
			return err
		}
	}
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
