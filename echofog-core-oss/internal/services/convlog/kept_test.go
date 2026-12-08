package convlog

import (
	"crypto/ed25519"
	"encoding/json"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/storage"
)

// countingStore counts the readings of the stored events of conversations.
type countingStore struct {
	storage.Storage
	reads *int
}

func (s countingStore) FindValues(prefix []byte, limit int) ([]storage.Entry, error) {
	if strings.HasPrefix(string(prefix), pfxEvent) {
		*s.reads++
	}
	return s.Storage.FindValues(prefix, limit)
}

// How many events a conversation holds is told by its state, not by reading them.
func TestKeptCountsTheEventsOfAConversationWithoutReadingThem(t *testing.T) {
	a, b := newAccount(t), newAccount(t)
	la := replica(t, a)
	st := memStore(t)
	reads := 0
	lb := New(countingStore{st, &reads}, b.pub, func(m []byte) ([]byte, error) { return ed25519.Sign(b.priv, m), nil })
	ca, cb := DM(a.id, b.id), DM(b.id, a.id)
	var raws [][]byte
	for i := 0; i < 4; i++ {
		r, _ := mustF(t)(la.AppendMessage(ca, "письмо", 0, "", EventID{}, EventID{}))
		raws = append(raws, r)
	}
	if n := lb.Kept(cb); n != 0 {
		t.Fatalf("a conversation there is not: %d", n)
	}
	ingest(t, lb, cb, raws[0], raws[2], raws[2]) // a number is missing, one comes twice
	reads = 0
	if n := lb.Kept(cb); n != 2 || reads != 0 {
		t.Fatalf("%d events after %d readings, want 2 and none", n, reads)
	}
	// the state an older build wrote has no count: it is made once
	key := metaKey(lb.bc(cb.ID))
	raw, err := st.Get(key)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	delete(m, "kept")
	delete(m, "counted")
	if raw, err = json.Marshal(m); err != nil {
		t.Fatal(err)
	}
	if err := st.Set(key, raw); err != nil {
		t.Fatal(err)
	}
	ingest(t, lb, cb, raws[1])
	reads = 0
	if n := lb.Kept(cb); n != 3 || reads != 1 {
		t.Fatalf("an older state: %d events after %d readings, want 3 and one", n, reads)
	}
	ingest(t, lb, cb, raws[3])
	reads = 0
	if n := lb.Kept(cb); n != 4 || reads != 0 {
		t.Fatalf("after counting: %d events after %d readings, want 4 and none", n, reads)
	}
}
