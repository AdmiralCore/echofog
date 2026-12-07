package node

import (
	"errors"

	"github.com/echofog/echofog-core/internal/storage"
)

// In protocol 2 the node's database holds nothing but what unlocks the profile: it is read at the start and closed, so
// a stop does not wait for it to flush (WIN-STOP-SLOW). The few things that need it later — the password, the
// remembered unlock, the recovery phrase of the wallet — open it for their own time, one after the other.

var errProfileClosed = errors.New("the profile database is not open")

// useProfile opens the database for one operation, if the node does not keep it open, and returns what closes it again.
// Operations take turns: the second waits for the first.
func (n *Node) useProfile() (done func(), err error) {
	n.profileMu.Lock()
	if n.Storage != nil {
		return n.profileMu.Unlock, nil
	}
	db, err := n.openDB()
	if err != nil {
		n.profileMu.Unlock()
		return nil, err
	}
	n.held.Store(&heldStore{db})
	return func() {
		n.held.Store(nil)
		db.Close()
		n.profileMu.Unlock()
	}, nil
}

// closeProfile gives the database up after the start of protocol 2.
func (n *Node) closeProfile() {
	n.profileMu.Lock()
	defer n.profileMu.Unlock()
	if n.Storage != nil {
		n.Storage.Close()
		n.Storage = nil
	}
}

type heldStore struct{ storage.Storage }

// profileStore is the database as the identity sees it: the one the node keeps open, below its encrypting layer, or
// else the one the operation under way has opened.
type profileStore struct{ n *Node }

func (p profileStore) db() storage.Storage {
	if st := p.n.Storage; st != nil {
		if sealed, ok := st.(*storage.Sealed); ok {
			return sealed.Inner()
		}
		return st
	}
	if h := p.n.held.Load(); h != nil {
		return h.Storage
	}
	return nil
}

func (p profileStore) Set(key, value []byte) error {
	if db := p.db(); db != nil {
		return db.Set(key, value)
	}
	return errProfileClosed
}

func (p profileStore) Get(key []byte) ([]byte, error) {
	if db := p.db(); db != nil {
		return db.Get(key)
	}
	return nil, errProfileClosed
}

func (p profileStore) Delete(key []byte) error {
	if db := p.db(); db != nil {
		return db.Delete(key)
	}
	return errProfileClosed
}

func (p profileStore) FindValues(prefix []byte, limit int) ([]storage.Entry, error) {
	if db := p.db(); db != nil {
		return db.FindValues(prefix, limit)
	}
	return nil, errProfileClosed
}

func (p profileStore) FindValuesSeek(prefix, startKey []byte, limit int) ([]storage.Entry, error) {
	if db := p.db(); db != nil {
		return db.FindValuesSeek(prefix, startKey, limit)
	}
	return nil, errProfileClosed
}

func (p profileStore) Exists(key []byte) bool {
	db := p.db()
	return db != nil && db.Exists(key)
}

// Close does nothing: the database belongs to the node.
func (profileStore) Close() {}
