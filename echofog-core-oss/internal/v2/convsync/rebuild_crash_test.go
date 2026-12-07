package convsync

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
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
	l.RebuildIfNeeded(c)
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
