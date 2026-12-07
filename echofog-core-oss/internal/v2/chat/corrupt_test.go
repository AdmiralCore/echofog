package chat

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"

	"github.com/dgraph-io/badger/v4"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// One damaged record of the outbox costs that message, not the start of the chat.
func TestCorruptOutboxRecord(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	w.down[b.self.Node] = true
	for i := 0; i < 3; i++ {
		if _, err := a.svc.Send(context.Background(), b.self.Node, &chatpb.PersonalMessageProto{}); err != nil {
			t.Fatal(err)
		}
	}
	a.close()
	o := badger.DefaultOptions(filepath.Join(a.dir, "v2"))
	o.Logger = nil
	db, err := badger.Open(o)
	if err != nil {
		t.Fatal(err)
	}
	cut := false
	err = db.Update(func(txn *badger.Txn) error {
		it := txn.NewIterator(badger.DefaultIteratorOptions)
		defer it.Close()
		for it.Rewind(); it.Valid(); it.Next() {
			k := it.Item().KeyCopy(nil)
			if !bytes.Contains(k, []byte("v2/chat/outbox")) || !bytes.Contains(k, []byte(outPrefix)) {
				continue
			}
			v, err := it.Item().ValueCopy(nil)
			if err != nil {
				return err
			}
			cut = true
			return txn.Set(k, v[:len(v)-3])
		}
		return nil
	})
	if cerr := db.Close(); err != nil || cerr != nil || !cut {
		t.Fatal(cut, err, cerr)
	}
	a.open() // fails the test when the service does not start
	if n := len(a.svc.items); n != 2 {
		t.Fatalf("%d messages left in the outbox, want 2", n)
	}
}
