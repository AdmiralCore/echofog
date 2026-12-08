package convlog

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// pollWorld: an owner f and members x, y of one group, and a reader s (who may react but not write).
type pollWorld struct {
	c              Conv
	f, x, y, s     account
	lf, lx, ly, ls *Log
}

func newPollWorld(t *testing.T, name string) *pollWorld {
	t.Helper()
	w := &pollWorld{f: newAccount(t), x: newAccount(t), y: newAccount(t), s: newAccount(t), c: Group(name)}
	rules := testRules{founder: w.f.id}
	w.lf, w.lx, w.ly, w.ls = groupReplica(t, w.f, rules), groupReplica(t, w.x, rules), groupReplica(t, w.y, rules), groupReplica(t, w.s, rules)
	r := member(t, w.lf, w.c, roster(w.f, "owner", w.x, "member", w.y, "member", w.s, "subscriber"))
	for _, l := range []*Log{w.lx, w.ly, w.ls} {
		ingest(t, l, w.c, r)
	}
	return w
}

func (w *pollWorld) post(t *testing.T, multi bool) ([]byte, EventID) {
	t.Helper()
	raw, id, err := w.lf.AppendPoll(w.c, "", PollSpec{Question: "Where do we meet?", Options: []string{"Mon", "Tue", "Wed"}, Multi: multi}, EventID{}, EventID{})
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []*Log{w.lx, w.ly, w.ls} {
		ingest(t, l, w.c, raw)
	}
	return raw, id
}

func tally(t *testing.T, l *Log, c Conv, id EventID) string {
	t.Helper()
	m, ok := l.Message(c, id)
	if !ok || m.Poll == nil {
		t.Fatalf("no poll: %v %+v", ok, m)
	}
	p := *m.Poll
	p.Mine = nil // mine differs per node by design
	b, _ := json.Marshal(p)
	return string(b)
}

func counts(t *testing.T, l *Log, c Conv, id EventID) []int {
	t.Helper()
	m, _ := l.Message(c, id)
	var out []int
	for _, o := range m.Poll.Options {
		out = append(out, o.Count)
	}
	return out
}

func eq(a []int, b ...int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Every node that holds the same events shows the same totals, whatever order they came in.
func TestPollTotalsAreTheSameOnEveryNode(t *testing.T) {
	w := newPollWorld(t, "poll-totals")
	_, id := w.post(t, true)
	vx, _, err := w.lx.AppendPollVote(w.c, id, []uint32{0})
	if err != nil {
		t.Fatal(err)
	}
	vy, _, err := w.ly.AppendPollVote(w.c, id, []uint32{2, 1})
	if err != nil {
		t.Fatal(err)
	}
	vf, _, err := w.lf.AppendPollVote(w.c, id, []uint32{0, 2})
	if err != nil {
		t.Fatal(err)
	}
	ingestAll(w.lf, w.c, [][]byte{vx, vy})
	ingestAll(w.lx, w.c, [][]byte{vf, vy})
	ingestAll(w.ly, w.c, [][]byte{vy, vf, vx})
	ingestAll(w.ls, w.c, [][]byte{vf, vx, vy})
	want := tally(t, w.lf, w.c, id)
	for name, l := range map[string]*Log{"x": w.lx, "y": w.ly, "reader": w.ls} {
		if got := tally(t, l, w.c, id); got != want {
			t.Fatalf("%s sees %s, owner %s", name, got, want)
		}
	}
	if c := counts(t, w.lf, w.c, id); !eq(c, 2, 1, 2) {
		t.Fatalf("totals %v", c)
	}
	m, _ := w.lx.Message(w.c, id)
	if m.Kind != "poll" || m.Poll.Voters != 3 || len(m.Poll.Options[0].By) != 2 || len(m.Poll.Mine) != 1 {
		t.Fatalf("shown wrongly: %+v", m.Poll)
	}
}

// Two votes of one member: the later one replaces the earlier in either order of arrival; withdrawing removes it.
func TestPollLatestVoteOfAMemberWins(t *testing.T) {
	w := newPollWorld(t, "poll-race")
	_, id := w.post(t, false)
	v1, _, _ := w.lx.AppendPollVote(w.c, id, []uint32{0})
	v2, _, _ := w.lx.AppendPollVote(w.c, id, []uint32{1})
	ingestAll(w.lf, w.c, [][]byte{v1, v2})
	ingestAll(w.ly, w.c, [][]byte{v2, v1})
	for name, l := range map[string]*Log{"f": w.lf, "y": w.ly, "x": w.lx} {
		if c := counts(t, l, w.c, id); !eq(c, 0, 1, 0) {
			t.Fatalf("%s counts %v", name, c)
		}
	}
	v3, _, _ := w.lx.AppendPollVote(w.c, id, nil)
	ingestAll(w.lf, w.c, [][]byte{v3})
	if c := counts(t, w.lf, w.c, id); !eq(c, 0, 0, 0) {
		t.Fatalf("withdrawn vote counts %v", c)
	}
}

// A vote made after the author closed the poll does not count; one made before does, even if it arrives later.
func TestPollVoteAfterCloseIsDropped(t *testing.T) {
	w := newPollWorld(t, "poll-close")
	_, id := w.post(t, false)
	early, _, _ := w.lx.AppendPollVote(w.c, id, []uint32{0})
	ingestAll(w.lf, w.c, [][]byte{early})
	cl, _, err := w.lf.AppendPollClose(w.c, id)
	if err != nil {
		t.Fatal(err)
	}
	ingestAll(w.ly, w.c, [][]byte{cl})
	late, _, err := w.ly.AppendPollVote(w.c, id, []uint32{2})
	if err != nil {
		t.Fatal(err) // the vote is written; it just does not count
	}
	// someone else tries to close it: not the author, no effect
	other, _, _ := w.lx.AppendPollClose(w.c, id)
	for name, l := range map[string]*Log{"f": w.lf, "y": w.ly, "x": w.lx} {
		ingestAll(l, w.c, [][]byte{late, early, cl, other})
		m, _ := l.Message(w.c, id)
		if !m.Poll.Closed || !eq(counts(t, l, w.c, id), 1, 0, 0) || m.Poll.Voters != 1 {
			t.Fatalf("%s: %+v", name, m.Poll)
		}
	}
	// a member that closes a poll that is not theirs does not close it for others
	_, id2 := w.post(t, false)
	o2, _, _ := w.lx.AppendPollClose(w.c, id2)
	ingestAll(w.lf, w.c, [][]byte{o2})
	if m, _ := w.lf.Message(w.c, id2); m.Poll.Closed {
		t.Fatal("a stranger closed the poll")
	}
}

// A reader (no right to write) cannot vote; the event is refused at application everywhere. Votes on a message that is
// no poll, for options that do not exist, or several choices on a single-choice poll count for nothing.
func TestPollVoteNeedsTheRightToWrite(t *testing.T) {
	w := newPollWorld(t, "poll-rights")
	_, id := w.post(t, false)
	if _, _, err := w.ls.AppendPollVote(w.c, id, []uint32{0}); err != ErrForbidden {
		t.Fatalf("a reader voted: %v", err)
	}
	forged, _, err := w.ls.AppendKept(w.c, Draft{Kind: KindPollVote, Target: id, Body: encodeBody(&PollVoteBody{Choices: []uint32{1}})})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.lf.Ingest(w.c, forged); err != ErrForbidden {
		t.Fatalf("a forged vote was taken: %v", err)
	}
	if c := counts(t, w.lf, w.c, id); !eq(c, 0, 0, 0) {
		t.Fatalf("counted %v", c)
	}
	bad1, _, _ := w.lx.AppendKept(w.c, Draft{Kind: KindPollVote, Target: id, Body: encodeBody(&PollVoteBody{Choices: []uint32{0, 1}})}) // single choice poll
	bad2, _, _ := w.ly.AppendKept(w.c, Draft{Kind: KindPollVote, Target: id, Body: encodeBody(&PollVoteBody{Choices: []uint32{7}})})    // no such option
	ingestAll(w.lf, w.c, [][]byte{bad1, bad2})
	if m, _ := w.lf.Message(w.c, id); m.Poll.Voters != 0 {
		t.Fatalf("invalid votes counted: %+v", m.Poll)
	}
}

// The same event twice, and a vote before its poll, change nothing.
func TestPollReplayAndVoteBeforePoll(t *testing.T) {
	w := newPollWorld(t, "poll-replay")
	raw, id, err := w.lf.AppendPoll(w.c, "", PollSpec{Question: "q", Options: []string{"a", "b"}}, EventID{}, EventID{})
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, w.lx, w.c, raw)
	v, _, _ := w.lx.AppendPollVote(w.c, id, []uint32{1})
	// y gets the vote before the poll
	ingestAll(w.ly, w.c, [][]byte{v})
	ingestAll(w.ly, w.c, [][]byte{raw})
	_, fresh, err := w.ly.Ingest(w.c, v)
	if err != nil || fresh {
		t.Fatalf("replay: fresh=%v err=%v", fresh, err)
	}
	if c := counts(t, w.ly, w.c, id); !eq(c, 0, 1) {
		t.Fatalf("counts %v", c)
	}
}

func TestPollLimits(t *testing.T) {
	w := newPollWorld(t, "poll-limits")
	opts := func(n int) []string {
		var o []string
		for i := 0; i < n; i++ {
			o = append(o, string(rune('a'+i)))
		}
		return o
	}
	for name, s := range map[string]PollSpec{
		"one option":      {Question: "q", Options: opts(1)},
		"eleven options":  {Question: "q", Options: opts(11)},
		"no question":     {Question: " ", Options: opts(2)},
		"long question":   {Question: strings.Repeat("я", 301), Options: opts(2)},
		"long option":     {Question: "q", Options: []string{"a", strings.Repeat("b", 101)}},
		"repeated option": {Question: "q", Options: []string{"a", "a"}},
	} {
		if _, _, err := w.lf.AppendPoll(w.c, "", s, EventID{}, EventID{}); err != ErrBadPoll {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, _, err := w.lf.AppendPoll(w.c, "", PollSpec{Question: strings.Repeat("я", 300), Options: []string{strings.Repeat("ы", 100), "b"}}, EventID{}, EventID{}); err != nil {
		t.Fatalf("a poll at the limits: %v", err)
	}
	_, id := w.post(t, true)
	if _, _, err := w.lx.AppendPollVote(w.c, id, []uint32{10}); err != ErrBadPoll {
		t.Fatalf("an index past the limit: %v", err)
	}
	// a forged poll message with a bad definition is refused by everybody
	forged, _, _ := w.lx.AppendKept(w.c, Draft{Kind: KindMsg, Body: encodeBody(&MsgBody{Text: "q", Poll: &PollDef{Question: "q", Options: []string{"only"}}})})
	if _, _, err := w.lf.Ingest(w.c, forged); err == nil {
		t.Fatal("a poll with one option was taken")
	}
}

// A poll with a time limit: a vote made before closes_at counts, one made after does not, and the poll shows closed.
func TestPollClosesAtItsTime(t *testing.T) {
	w := newPollWorld(t, "poll-time")
	raw, id, err := w.lf.AppendPoll(w.c, "", PollSpec{Question: "q", Options: []string{"a", "b"}, ClosesAt: time.Now().Add(600 * time.Millisecond).UnixMilli()}, EventID{}, EventID{})
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, w.lx, w.c, raw)
	ingest(t, w.ly, w.c, raw)
	early, _, _ := w.lx.AppendPollVote(w.c, id, []uint32{0})
	if m, _ := w.lx.Message(w.c, id); m.Poll.Closed {
		t.Fatal("closed before its time")
	}
	time.Sleep(700 * time.Millisecond)
	late, _, _ := w.ly.AppendPollVote(w.c, id, []uint32{1})
	ingestAll(w.lf, w.c, [][]byte{raw, late, early})
	m, _ := w.lf.Message(w.c, id)
	if !m.Poll.Closed || !eq(counts(t, w.lf, w.c, id), 1, 0) || m.Poll.Voters != 1 {
		t.Fatalf("%+v", m.Poll)
	}
}

// A vote dated at or after the poll's closes_at counts for nothing, whoever got it first; one dated before it counts
// (POLISH-2: the deadline was not under any test).
func TestPollVoteAfterTheDeadlineIsDropped(t *testing.T) {
	w := newPollWorld(t, "poll-deadline")
	at := time.Now()
	for _, l := range []*Log{w.lf, w.lx, w.ly, w.ls} {
		l.SetClock(func() time.Time { return at })
	}
	closes := at.Add(10 * time.Minute).UnixMilli()
	raw, id, err := w.lf.AppendPoll(w.c, "", PollSpec{Question: "Where do we meet?", Options: []string{"Mon", "Tue", "Wed"}, ClosesAt: closes}, EventID{}, EventID{})
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []*Log{w.lx, w.ly, w.ls} {
		ingest(t, l, w.c, raw)
	}
	at = at.Add(5 * time.Minute)
	early, _, err := w.lx.AppendPollVote(w.c, id, []uint32{0})
	if err != nil {
		t.Fatal(err)
	}
	at = at.Add(6 * time.Minute) // 11 minutes after the poll: past the deadline
	late, _, err := w.ly.AppendPollVote(w.c, id, []uint32{2})
	if err != nil {
		t.Fatal(err) // the vote is written; it just does not count
	}
	for name, l := range map[string]*Log{"f": w.lf, "x": w.lx, "y": w.ly, "s": w.ls} {
		ingestAll(l, w.c, [][]byte{late, early})
		m, _ := l.Message(w.c, id)
		if !eq(counts(t, l, w.c, id), 1, 0, 0) || m.Poll.Voters != 1 {
			t.Fatalf("%s: %+v", name, m.Poll)
		}
	}
}
