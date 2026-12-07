package convlog

import (
	"testing"
	"time"
)

// A dated-ahead event of someone else waits until its date is near, then counts (EVENT-CLOCK-SKEW-1).
func TestAnEventDatedAheadWaitsForItsDate(t *testing.T) {
	a, b := newAccount(t), newAccount(t)
	ca, c := DM(a.id, b.id), DM(b.id, a.id)
	la, lb := replica(t, a), replica(t, b)
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	now := t0
	lb.SetClock(func() time.Time { return now })
	la.SetClock(func() time.Time { return t0 })

	raw, _, err := la.Append(ca, Draft{Kind: KindMsg, TsMs: t0.Add(10 * time.Minute).UnixMilli(), Body: encodeBody(&MsgBody{Text: "from the future"})})
	if err != nil {
		t.Fatal(err)
	}
	ok, _, err := lb.Ingest(c, raw)
	_ = ok
	if err != nil && err != ErrFuture {
		t.Fatalf("ingest: %v", err)
	}
	if texts(t, lb, c)["from the future"] {
		t.Fatal("an event dated 10 minutes ahead counts at once")
	}
	now = t0.Add(4 * time.Minute) // its date is still more than the skew away
	if texts(t, lb, c)["from the future"] {
		t.Fatal("the event counts 6 minutes before its date")
	}
	now = t0.Add(6 * time.Minute) // within the skew of its date
	if !texts(t, lb, c)["from the future"] {
		t.Fatal("the event does not count once its date is near")
	}
}

// An event within the skew counts at once.
func TestAnEventWithinTheSkewCountsAtOnce(t *testing.T) {
	a, b := newAccount(t), newAccount(t)
	ca, c := DM(a.id, b.id), DM(b.id, a.id)
	la, lb := replica(t, a), replica(t, b)
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	la.SetClock(func() time.Time { return t0 })
	lb.SetClock(func() time.Time { return t0 })
	raw, _, err := la.Append(ca, Draft{Kind: KindMsg, TsMs: t0.Add(2 * time.Minute).UnixMilli(), Body: encodeBody(&MsgBody{Text: "a little ahead"})})
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, lb, c, raw)
	if !texts(t, lb, c)["a little ahead"] {
		t.Fatal("a clock that is a little off drops or holds the event")
	}
}

// After a ban, what the banned author wrote without knowing of it does not count, in any order of arrival.
func TestAfterABanTheLateEventsOfTheBannedDoNotCount(t *testing.T) {
	f, x, y := newAccount(t), newAccount(t), newAccount(t)
	c := Group("skew")
	rules := testRules{founder: f.id}
	lf, lx, ly1, ly2 := groupReplica(t, f, rules), groupReplica(t, x, rules), groupReplica(t, y, rules), groupReplica(t, y, rules)
	r := member(t, lf, c, roster(f, "owner", x, "member", y, "member"))
	for _, l := range []*Log{lx, ly1, ly2} {
		ingest(t, l, c, r)
	}
	// the banned one writes before the ban; this counts
	early, earlyID := say(t, lx, c, "before the ban")
	ingest(t, lf, c, early)
	pollRaw, poll, err := lf.AppendPoll(c, "", PollSpec{Question: "q", Options: []string{"a", "b"}}, EventID{}, EventID{})
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, lx, c, pollRaw)
	// the founder goes on talking, so the ban is dated far past what x writes next (x's own clock is behind)
	var chatter [][]byte
	for i := 0; i < 8; i++ {
		raw, _ := say(t, lf, c, "founder talks "+string(rune('a'+i)))
		chatter = append(chatter, raw)
	}
	ban := member(t, lf, c, &MemberBody{Action: MemberBan, Member: x.pub})

	// x does not know of the ban: a message, a reaction and a vote on top of its own old chain
	late, _ := say(t, lx, c, "after the ban")
	react, _, err := lx.AppendReact(c, earlyID, "+", true)
	if err != nil {
		t.Fatal(err)
	}
	vote, _, err := lx.AppendPollVote(c, poll, []uint32{0})
	if err != nil {
		t.Fatal(err)
	}
	all := append(append([][]byte{pollRaw, early}, chatter...), ban, late, react, vote)
	rev := [][]byte{vote, react, late, ban}
	for i := len(chatter) - 1; i >= 0; i-- {
		rev = append(rev, chatter[i])
	}
	rev = append(rev, early, pollRaw)
	ingestAll(ly1, c, all)
	ingestAll(ly2, c, rev)

	for i, l := range []*Log{ly1, ly2} {
		got := texts(t, l, c)
		if !got["before the ban"] {
			t.Fatalf("node %d: the legitimate message before the ban is lost", i)
		}
		if got["after the ban"] {
			t.Fatalf("node %d: a message of the banned author after the ban counts", i)
		}
		for _, n := range counts(t, l, c, poll) {
			if n != 0 {
				t.Fatalf("node %d: a vote of the banned author counts: %v", i, counts(t, l, c, poll))
			}
		}
		if m, ok := l.Message(c, earlyID); ok && len(m.Reactions) != 0 {
			t.Fatalf("node %d: a reaction of the banned author after the ban counts: %v", i, m.Reactions)
		}
	}
}
