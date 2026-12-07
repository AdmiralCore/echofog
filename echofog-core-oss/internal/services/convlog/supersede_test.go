package convlog

import "testing"

// bodies counts the events of a kind in an export that still carry their body, and those that are tombstones.
func bodies(t *testing.T, l *Log, c Conv, kind uint32) (full, tomb int) {
	t.Helper()
	for _, raw := range l.Export(c, 1<<30) {
		e, _, err := Decode(raw)
		if err != nil || e.Kind != kind {
			continue
		}
		if Stripped(e) {
			tomb++
		} else {
			full++
		}
	}
	return
}

// 1031b: a member's earlier vote, reaction or edit loses its body when a newer one replaces it; the verdict, the
// version vector and the view are the same on a node that gets the tombstones by sync.
func TestSupersedeVotesKeepOneBody(t *testing.T) {
	w := newPollWorld(t, "supersede")
	_, id := w.post(t, false)
	n := 10000
	if testing.Short() {
		n = 500
	}
	for i := 0; i < n; i++ {
		raw, _, err := w.lx.AppendPollVote(w.c, id, []uint32{uint32(i % 3)})
		if err != nil {
			t.Fatal(err)
		}
		ingest(t, w.ly, w.c, raw)
	}
	full, tomb := bodies(t, w.ly, w.c, KindPollVote)
	if full != 1 || tomb != n-1 {
		t.Fatalf("bodies %d, tombstones %d", full, tomb)
	}
	// a node that gets the log as it is kept now
	lz := w.ls
	ingestAll(lz, w.c, w.ly.Export(w.c, 1<<30))
	if a, b := tally(t, w.ly, w.c, id), tally(t, lz, w.c, id); a != b {
		t.Fatalf("views differ:\n%s\n%s", a, b)
	}
	if !eq(counts(t, lz, w.c, id), 0, 1, 0) { // vote n-1 = 9999 or 499: index (n-1)%3
		if !eq(counts(t, lz, w.c, id), 1, 0, 0) && !eq(counts(t, lz, w.c, id), 0, 0, 1) {
			t.Fatalf("counts %v", counts(t, lz, w.c, id))
		}
	}
	my, _ := w.ly.Meta(w.c)
	mz, _ := lz.Meta(w.c)
	if my.VV[peerHex(AuthorID(&Event{Author: w.x.pub}))] != mz.VV[peerHex(AuthorID(&Event{Author: w.x.pub}))] {
		t.Fatalf("version vectors differ: %v / %v", my.VV, mz.VV)
	}
}

// An older vote that arrives after the newer one is stored as a tombstone at once, in any order.
func TestSupersedeLateOldVote(t *testing.T) {
	w := newPollWorld(t, "supersede-late")
	_, id := w.post(t, false)
	var raws [][]byte
	for i := 0; i < 5; i++ {
		raw, _, _ := w.lx.AppendPollVote(w.c, id, []uint32{uint32(i % 3)})
		raws = append(raws, raw)
	}
	for i := len(raws) - 1; i >= 0; i-- { // newest first (a gap holds the rest: apply in two passes)
		_, _, _ = w.ly.Ingest(w.c, raws[i])
	}
	ingestAll(w.ly, w.c, raws)
	if full, tomb := bodies(t, w.ly, w.c, KindPollVote); full != 1 || tomb != 4 {
		t.Fatalf("bodies %d, tombstones %d", full, tomb)
	}
}

func TestSupersedeReactAndEdits(t *testing.T) {
	w := newPollWorld(t, "supersede-edit")
	raw, id, err := w.lx.AppendMessage(w.c, "hello", 0, "", EventID{}, EventID{})
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, w.ly, w.c, raw)
	for i := 0; i < 200; i++ {
		e, _, err := w.lx.AppendEdit(w.c, id, "v"+string(rune('a'+i%26)))
		if err != nil {
			t.Fatal(err)
		}
		ingest(t, w.ly, w.c, e)
		r, _, err := w.lx.AppendReact(w.c, id, "👍", i%2 == 0)
		if err != nil {
			t.Fatal(err)
		}
		ingest(t, w.ly, w.c, r)
	}
	if full, tomb := bodies(t, w.ly, w.c, KindEdit); full != 1 || tomb != 199 {
		t.Fatalf("edits: bodies %d, tombstones %d", full, tomb)
	}
	if full, tomb := bodies(t, w.ly, w.c, KindReact); full != 1 || tomb != 199 {
		t.Fatalf("reacts: bodies %d, tombstones %d", full, tomb)
	}
	del, _, err := w.lx.AppendDelete(w.c, id)
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, w.ly, w.c, del)
	if full, _ := bodies(t, w.ly, w.c, KindEdit); full != 0 {
		t.Fatalf("after the deletion %d edit bodies remain", full)
	}
}
