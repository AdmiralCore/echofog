package convsync

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dgraph-io/badger/v4"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/storage"
	"github.com/echofog/echofog-core/internal/v2/secret"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// phoneKV is a namespace of a real store opened with the phone's memory cap: one transaction takes little there.
func phoneKV(t *testing.T) (store.KV, *store.IDs) {
	t.Helper()
	key := make([]byte, 32)
	key[0] = 9
	sk := secret.New(key)
	st, err := store.Open(store.Options{Dir: filepath.Join(t.TempDir(), "v2"), Key: sk, MemCapMB: 32})
	if err != nil {
		t.Fatal(err)
	}
	ids, err := store.NewIDs(sk)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ids.Close(); _ = st.Close(); sk.Destroy() })
	return st.Store("v2/app/convs"), ids
}

// BatchLimit passes the limit of the store through the dying wrapper.
func (k dyingKV) BatchLimit() (int, int) {
	if l, ok := k.KV.(interface{ BatchLimit() (int, int) }); ok {
		return l.BatchLimit()
	}
	return 0, 0
}

// countingKV counts the batches a store refused as too big.
type countingKV struct {
	store.KV
	tooBig *int
}

func (k countingKV) ApplyBatch(sets []store.Entry, dels [][]byte) error {
	err := k.KV.(batcher).ApplyBatch(sets, dels)
	if errors.Is(err, badger.ErrTxnTooBig) {
		*k.tooBig++
	}
	return err
}

func (k countingKV) BatchLimit() (int, int) {
	return k.KV.(interface{ BatchLimit() (int, int) }).BatchLimit()
}

// A record larger than any transaction of the phone's store is still written: refused for good it would be asked
// for again and again.
func TestABatchNoTransactionTakesIsStillWritten(t *testing.T) {
	kv, ids := phoneKV(t)
	st := &kvStorage{kv: kv, ids: ids}
	var sets []storage.Entry
	for i := 0; i < 100; i++ {
		sets = append(sets, storage.Entry{Key: []byte{'k', byte(i)}, Value: make([]byte, 20<<10)})
	}
	if err := st.ApplyBatch(sets, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := st.Get(sets[99].Key); err != nil || len(got) != 20<<10 {
		t.Fatalf("not written: %v", err)
	}
}

// askRebuild marks the conversation to be computed again, as a late membership event does.
func askRebuild(t *testing.T, kv store.KV) {
	t.Helper()
	entries, err := kv.Scan([]byte("cl/v/"), 10)
	if err != nil || len(entries) != 1 {
		t.Fatalf("meta: %d entries, %v", len(entries), err)
	}
	var m convlog.Meta
	if err := json.Unmarshal(entries[0].Value, &m); err != nil {
		t.Fatal(err)
	}
	m.Rebuild = true
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := kv.Put(entries[0].Key, raw); err != nil {
		t.Fatal(err)
	}
}

func historyLen(t *testing.T, l *convlog.Log, c convlog.Conv) int {
	t.Helper()
	n, cursor := 0, ""
	for {
		page, next, err := l.History(c, cursor, 200)
		if err != nil {
			t.Fatal(err)
		}
		n += len(page)
		if next == "" || len(page) == 0 {
			return n
		}
		cursor = next
	}
}

// A long chat is computed again on a phone's store, and a kill in the middle leaves nothing missing after the next
// rebuild.
func TestRebuildOfALongChatOnAPhone(t *testing.T) {
	const total = 2500
	a, b := newWho(t), newWho(t)
	c := convlog.DM(a.id(), b.id())
	kv, ids := phoneKV(t)
	l := logOn(kv, ids, a)
	text := strings.Repeat("x", 600)
	for i := 0; i < total; i++ {
		if _, _, err := l.AppendMessage(c, text, 0, "", convlog.EventID{}, convlog.EventID{}); err != nil {
			t.Fatal(err)
		}
	}
	askRebuild(t, kv)
	tooBig := 0
	l = logOn(countingKV{kv, &tooBig}, ids, a)
	l.RebuildIfNeeded(c)
	if tooBig != 0 {
		t.Fatalf("%d batches of the rebuild were larger than a transaction", tooBig)
	}
	if n := historyLen(t, l, c); n != total {
		t.Fatalf("after a rebuild: %d of %d messages", n, total)
	}
	for _, writes := range []int{1, 3, 8, 20} {
		askRebuild(t, kv)
		left := writes
		logOn(dyingKV{kv, &left}, ids, a).RebuildIfNeeded(c)
		again := logOn(kv, ids, a)
		again.RebuildIfNeeded(c)
		if n := historyLen(t, again, c); n != total {
			t.Fatalf("killed after %d writes of a rebuild: %d of %d messages", writes, n, total)
		}
	}
}
