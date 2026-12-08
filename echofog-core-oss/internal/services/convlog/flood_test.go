package convlog

import "testing"

// A member who floods the log with votes, reactions and edits: what each node keeps in memory (the views) stays
// bounded by the number of members and options, whatever the count of events. The events themselves stay in the
// log, one per (author, seq): that growth has no per-author limit yet (DOS-LIMITS-1, open question to the spec).
func TestFloodViewStaysBounded(t *testing.T) {
	w := newPollWorld(t, "flood")
	_, id := w.post(t, false)
	const n = 300
	before := w.ly.Kept(w.c)
	for i := 0; i < n; i++ {
		raw, _, err := w.lx.AppendPollVote(w.c, id, []uint32{uint32(i % 3)})
		if err != nil {
			t.Fatal(err)
		}
		ingest(t, w.ly, w.c, raw)
		raw, _, err = w.lx.AppendReact(w.c, id, "👍", i%2 == 0)
		if err != nil {
			t.Fatal(err)
		}
		ingest(t, w.ly, w.c, raw)
	}
	if c := counts(t, w.ly, w.c, id); len(c) != 3 || c[0]+c[1]+c[2] != 1 {
		t.Fatalf("one voter, one vote: %v", c)
	}
	m, _ := w.ly.Message(w.c, id)
	if m.Poll.Voters != 1 {
		t.Fatalf("voters %d", m.Poll.Voters)
	}
	if got := w.ly.Kept(w.c) - before; got != 2*n {
		t.Logf("kept events grew by %d for %d floods", got, 2*n)
	}
}
