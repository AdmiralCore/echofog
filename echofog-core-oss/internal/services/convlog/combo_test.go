package convlog

import (
	"encoding/json"
	"testing"
	"time"
)

// TestReactionViewCarriesTheTimeOfEachAuthor guards docs/protocol/v2/combos.md §1: a burst is
// counted from the author and the time of every reaction, so the rendered view must carry both,
// in the same order, after any sorting.
func TestReactionViewCarriesTheTimeOfEachAuthor(t *testing.T) {
	a, b := newAccount(t), newAccount(t)
	la, lb := replica(t, a), replica(t, b)
	ca, cb := DM(a.id, b.id), DM(b.id, a.id)
	raw, id := mustF(t)(la.AppendMessage(ca, "hello", 0, "", EventID{}, EventID{}))
	ingest(t, lb, cb, raw)

	la.now = func() time.Time { return time.UnixMilli(1_000_000) }
	lb.now = func() time.Time { return time.UnixMilli(1_000_600) }
	r1, _ := mustF(t)(la.AppendReact(ca, id, "🔥", true))
	r2, _ := mustF(t)(lb.AppendReact(cb, id, "🔥", true))
	ingest(t, la, ca, r2)
	ingest(t, lb, cb, r1)

	want := map[string]int64{peerHex(a.id): 1_000_000, peerHex(b.id): 1_000_600}
	for name, tc := range map[string]struct {
		log *Log
		c   Conv
	}{"alice": {la, ca}, "bob": {lb, cb}} {
		msg, ok := tc.log.Message(tc.c, id)
		if !ok || len(msg.Reactions) != 1 {
			t.Fatalf("%s: the reaction is missing: %+v", name, msg)
		}
		blob, err := json.Marshal(msg.Reactions[0])
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			By []string `json:"by"`
			At []int64  `json:"at"`
		}
		if err := json.Unmarshal(blob, &got); err != nil {
			t.Fatal(err)
		}
		if len(got.By) != 2 || len(got.At) != 2 {
			t.Fatalf("%s: by %v at %v", name, got.By, got.At)
		}
		for i, who := range got.By {
			if got.At[i] != want[who] {
				t.Fatalf("%s: %s reacted at %d, want %d (all: %v)", name, who, got.At[i], want[who], got.At)
			}
		}
	}
}
