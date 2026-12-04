package mailbox

import (
	"bytes"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/store"
)

// countedKV counts the records of the expiry index that are read: each of them is decrypted.
type countedKV struct {
	store.KV
	index *atomic.Int64
}

func (c countedKV) Scan(prefix []byte, limit int) ([]store.Entry, error) {
	return c.ScanFrom(prefix, nil, limit)
}

func (c countedKV) ScanFrom(prefix, start []byte, limit int) ([]store.Entry, error) {
	entries, err := c.KV.ScanFrom(prefix, start, limit)
	if bytes.HasPrefix(prefix, []byte(expiryIndexPrefix)) {
		c.index.Add(int64(len(entries)))
	}
	return entries, err
}

// Every request prunes first, under the lock of the whole mailbox: with nothing expired that must
// not cost more the more letters the relay holds.
func TestARequestReadsOneRecordOfTheExpiryIndexWhenNothingHasExpired(t *testing.T) {
	var read atomic.Int64
	f := newFixture(t, func(c *Config) { c.Store = countedKV{c.Store, &read} })
	p := f.peer(1)
	f.create(t, p, 0, false, 0)
	for i := range 200 {
		if st, _ := f.deposit(t, p, []byte(fmt.Sprint("letter ", i)), 0); st != StatusStored {
			t.Fatalf("deposit %d: status %d", i, st)
		}
	}
	read.Store(0)
	f.fetch(t, p, nil, 1, 0)
	if n := read.Load(); n > 1 {
		t.Fatalf("one fetch read %d records of the expiry index", n)
	}
}
