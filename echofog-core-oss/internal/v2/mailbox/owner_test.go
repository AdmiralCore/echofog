package mailbox

import (
	"bytes"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// onDisk reports whether any key or value of the relay's store holds id as it is.
func onDisk(t *testing.T, kv store.KV, id []byte) bool {
	t.Helper()
	all, err := kv.Scan([]byte{}, store.MaxScanLimit)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range all {
		if bytes.Contains(e.Key, id) || bytes.Contains(e.Value, id) {
			return true
		}
	}
	return false
}

func ownerWorld(t *testing.T) (Config, Peer, QueueCreate) {
	t.Helper()
	tw, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tw.Destroy)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Key: tw.Account.StorageKey()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	hs, err := identity.NewKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hs.Destroy)
	cfg := Config{Self: [32]byte{1}, HS: hs, Store: st.Store("mailbox")}
	owner := Peer{Node: [32]byte(bytes.Repeat([]byte{0xA5}, 32)), SID: [16]byte{2}}
	signer, err := keys.NewEd25519Signer(bytes.Repeat([]byte{4}, 32))
	if err != nil {
		t.Fatal(err)
	}
	create := QueueCreate{Req: 1, Queue: bytes.Repeat([]byte{3}, QueueSize), AuthKey: signer.Public(), Public: true, PowBits: 8}
	return cfg, owner, create
}

// knows reports whether the relay tells p apart as the owner of the queue: only the owner hears that
// its proof of work is wrong in an error.
func knows(t *testing.T, s *Server, p Peer, queue []byte) bool {
	t.Helper()
	_, _, err := s.Deposit(p, Deposit{Req: 2, Queue: queue, Blob: []byte("x"), Pow: 1})
	return err == ErrPowInvalid
}

func TestTheStoreOfARelayDoesNotNameTheOwnerOfAQueue(t *testing.T) {
	cfg, owner, create := ownerWorld(t)
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateQueue(owner, create); err != nil {
		t.Fatal(err)
	}
	if onDisk(t, cfg.Store, owner.Node[:]) {
		t.Fatal("the node ID of the owner is in the store")
	}
	if !knows(t, s, owner, create.Queue) || knows(t, s, Peer{Node: [32]byte{9}}, create.Queue) {
		t.Fatal("the owner is not told apart from others")
	}
}

// A record written with the owner's node ID is rewritten when the relay starts, and stays its owner's.
func TestARelayRewritesTheOwnersItKeptOpenly(t *testing.T) {
	cfg, owner, create := ownerWorld(t)
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateQueue(owner, create); err != nil {
		t.Fatal(err)
	}
	raw, err := cfg.Store.Get(queueKey(create.Queue))
	if err != nil {
		t.Fatal(err)
	}
	raw[0] = 2 // the layout that held the node ID
	copy(raw[queueRecordSize-32:], owner.Node[:])
	if err := cfg.Store.Put(queueKey(create.Queue), raw); err != nil {
		t.Fatal(err)
	}
	for start := range 2 {
		if s, err = New(cfg); err != nil {
			t.Fatal(err)
		}
		if onDisk(t, cfg.Store, owner.Node[:]) {
			t.Fatalf("start %d: the node ID of the owner is still in the store", start)
		}
		if !knows(t, s, owner, create.Queue) {
			t.Fatalf("start %d: the owner is not known any more", start)
		}
	}
}
