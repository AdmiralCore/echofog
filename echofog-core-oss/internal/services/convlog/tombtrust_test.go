package convlog

import "testing"

func tombstoneOf(t *testing.T, raw []byte) []byte {
	t.Helper()
	out, err := Encode(Strip(decoded(t, raw)))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func wantSeq(t *testing.T, l *Log, c Conv, a account) uint64 {
	t.Helper()
	for _, h := range l.Want(c).GetWant().GetHave() {
		if string(h.GetAuthor()) == string(a.id[:]) {
			return h.GetSeq()
		}
	}
	return 0
}

// A peer that hands over the newest vote without its body does not censor it: the receiver goes on asking, and the
// full copy of an honest peer takes the tombstone's place.
func TestABareNewestVoteIsAskedForAgain(t *testing.T) {
	w := newPollWorld(t, "bare")
	_, id := w.post(t, false)
	var votes [][]byte
	for i := 0; i < 3; i++ {
		raw, _, err := w.lx.AppendPollVote(w.c, id, []uint32{uint32(i)})
		if err != nil {
			t.Fatal(err)
		}
		votes = append(votes, raw)
	}
	honest, victim := w.lf, w.ly
	ingestAll(honest, w.c, votes)
	ingestAll(victim, w.c, [][]byte{votes[0], votes[1], tombstoneOf(t, votes[2])})

	if string(honest.Digest(w.c)) == string(victim.Digest(w.c)) {
		t.Fatal("the digest says nothing is lacking")
	}
	mh, _ := honest.Meta(w.c)
	author := peerHex(w.x.id)
	if got := wantSeq(t, victim, w.c, w.x); got >= mh.VV[author] {
		t.Fatalf("asks from %d, the honest node holds %d", got, mh.VV[author])
	}
	for _, m := range honest.answer(w.c, victim.Want(w.c).GetWant().GetHave(), authorRange{}) {
		for _, raw := range m.GetEvents().GetEvents() {
			_, _, _ = victim.Ingest(w.c, raw)
		}
	}
	if a, b := tally(t, honest, w.c, id), tally(t, victim, w.c, id); a != b {
		t.Fatalf("views differ:\n%s\n%s", a, b)
	}
	if string(honest.Digest(w.c)) != string(victim.Digest(w.c)) {
		t.Fatal("the digests still differ")
	}
}

// Tombstones with their replacement held, in either order, are taken at once.
func TestAReplacedTombstoneIsTakenAtOnce(t *testing.T) {
	w := newPollWorld(t, "bare-ok")
	_, id := w.post(t, false)
	var raws [][]byte // as a peer that replaced them hands them over: the old ones bare, ahead of what replaced them
	add := func(bare bool, raw []byte, _ EventID, err error) {
		if err != nil {
			t.Fatal(err)
		}
		if bare {
			raw = tombstoneOf(t, raw)
		}
		raws = append(raws, raw)
	}
	r, i, err := w.lx.AppendPollVote(w.c, id, []uint32{0})
	add(true, r, i, err)
	r, i, err = w.lx.AppendPollVote(w.c, id, []uint32{1})
	add(false, r, i, err)
	r, msg, err := w.lx.AppendMessage(w.c, "hello", 0, "", EventID{}, EventID{})
	add(false, r, msg, err)
	r, i, err = w.lx.AppendReact(w.c, msg, "+", true)
	add(true, r, i, err)
	r, i, err = w.lx.AppendReact(w.c, msg, "+", false)
	add(false, r, i, err)
	r, i, err = w.lx.AppendEdit(w.c, msg, "one")
	add(true, r, i, err)
	r, i, err = w.lx.AppendDelete(w.c, msg)
	add(false, r, i, err)

	backwards := make([][]byte, 0, len(raws))
	for k := len(raws) - 1; k >= 0; k-- {
		backwards = append(backwards, raws[k])
	}
	ingestAll(w.ly, w.c, raws)
	ingestAll(w.ls, w.c, backwards)
	for _, l := range []*Log{w.ly, w.ls} {
		m, _ := l.Meta(w.c)
		if len(m.Bare) != 0 {
			t.Fatalf("still unconfirmed: %v", m.Bare)
		}
	}
	if string(w.ly.Digest(w.c)) != string(w.ls.Digest(w.c)) {
		t.Fatal("two nodes that got the same events differ")
	}
}

// One member's pile of bare votes does not take the marks away from another.
func TestOneMembersTombstonesDoNotHideAnothers(t *testing.T) {
	w := newPollWorld(t, "bare-flood")
	_, id := w.post(t, false)
	var junk [][]byte
	for i := 0; i < maxBare+5; i++ {
		poll := EventID{byte(i), byte(i >> 8), 7}
		raw, _, err := w.ly.Append(w.c, Draft{Kind: KindPollVote, Target: poll, Body: encodeBody(&PollVoteBody{Choices: []uint32{0}})})
		if err != nil {
			t.Fatal(err)
		}
		junk = append(junk, tombstoneOf(t, raw))
	}
	vote, _, err := w.lx.AppendPollVote(w.c, id, []uint32{1})
	if err != nil {
		t.Fatal(err)
	}
	victim := w.ls
	ingestAll(victim, w.c, junk)
	ingestAll(victim, w.c, [][]byte{tombstoneOf(t, vote)})
	m, _ := victim.Meta(w.c)
	if got := wantSeq(t, victim, w.c, w.x); got >= m.VV[peerHex(w.x.id)] {
		t.Fatalf("the newest vote of x is not asked for again: asks from %d of %d", got, m.VV[peerHex(w.x.id)])
	}
	if len(m.Bare) > maxBarePerAuthor+1 {
		t.Fatalf("%d marks", len(m.Bare))
	}
}

// The bound of the unconfirmed tombstones is the author's, not each of their lanes': five devices get no more marks
// than one, and every lane keeps the mark that says from where to ask it again.
func TestFiveLanesDoNotGetFiveTimesTheMarks(t *testing.T) {
	w := newPollWorld(t, "bare-lanes")
	w.post(t, false)
	var junk [][]byte
	var writers []string
	for n := byte(1); n <= 5; n++ {
		w.ly.SetLane(func() []byte { return []byte{n} })
		writers = append(writers, writerName(w.y.id, []byte{n}))
		for i := 0; i < maxBarePerAuthor+5; i++ {
			poll := EventID{byte(i), n, 7}
			raw, _, err := w.ly.Append(w.c, Draft{Kind: KindPollVote, Target: poll, Body: encodeBody(&PollVoteBody{Choices: []uint32{0}})})
			if err != nil {
				t.Fatal(err)
			}
			junk = append(junk, tombstoneOf(t, raw))
		}
	}
	ingestAll(w.ls, w.c, junk)
	m, _ := w.ls.Meta(w.c)
	if len(m.Bare) > maxBarePerAuthor {
		t.Fatalf("%d marks of one author, at most %d", len(m.Bare), maxBarePerAuthor)
	}
	floors := m.bareFloors()
	for _, wr := range writers {
		if f, ok := floors[wr]; !ok || f != 0 {
			t.Errorf("lane %s is asked again from %d (marked: %v), want from the start", wr[len(wr)-2:], f, ok)
		}
	}
}
