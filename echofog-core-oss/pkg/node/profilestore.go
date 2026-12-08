package node

import (
	"errors"
	"time"

	"github.com/echofog/echofog-core/internal/protection/core/identity"
	"github.com/echofog/echofog-core/internal/storage"
)

// In protocol 2 the node's database holds nothing but what unlocks the profile: it is read at the start and closed, so
// a stop does not wait for it to flush (WIN-STOP-SLOW). The few things that need it later — the password, the
// remembered unlock, the recovery phrase of the wallet — open it for their own time, one after the other.

var errProfileClosed = errors.New("the profile database is not open")

// profileStopWait bounds the wait of a stop for an operation on the database: a change of the password derives keys
// twice and writes to a disk that may be slow, and the shell does not wait for a stop without end.
const profileStopWait = 10 * time.Second

// awaitProfile waits until no operation has the database open, and reports false if one still has after the limit.
func (n *Node) awaitProfile() bool {
	limit := n.profileWait
	if limit == 0 {
		limit = profileStopWait
	}
	free := make(chan struct{})
	go func() {
		n.profileMu.Lock()
		defer n.profileMu.Unlock()
		close(free)
	}()
	select {
	case <-free:
		return true
	case <-time.After(limit):
		return false
	}
}

// useProfile takes the profile for one operation on the identity and returns what gives it back. The root is in its
// file, so the database is opened only for a profile that has no sound one yet. Operations take turns: the second
// waits for the first.
func (n *Node) useProfile() (done func(), err error) {
	n.profileMu.Lock()
	if n.Storage != nil || n.rootFileSound() || !n.hasDatabase() {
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

// below is st without the encrypting layer: the identity root is encrypted itself.
func (profileStore) below(st storage.Storage) storage.Storage {
	if sealed, ok := st.(*storage.Sealed); ok {
		return sealed.Inner()
	}
	return st
}

func (p profileStore) db() storage.Storage {
	if st := p.n.Storage; st != nil {
		return p.below(st)
	}
	if h := p.n.held.Load(); h != nil {
		return h.Storage
	}
	return nil
}

// Set and Get take the identity's sealed root to its file (identityfile.go).
func (p profileStore) Set(key, value []byte) error {
	if string(key) == identity.RootRecordKey {
		return p.n.writeRoot(p.db(), value)
	}
	if db := p.db(); db != nil {
		return db.Set(key, value)
	}
	return errProfileClosed
}

func (p profileStore) Get(key []byte) ([]byte, error) {
	if string(key) == identity.RootRecordKey {
		return p.n.readRoot(p.db())
	}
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
