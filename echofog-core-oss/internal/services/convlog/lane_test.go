package convlog

import (
	"bytes"
	"crypto/ed25519"
	"fmt"
	"testing"
	"time"

	"github.com/dgraph-io/badger/v4"

	"github.com/echofog/echofog-core/internal/storage"
)

// device is one device of an account that writes in its own lane. A test of the lane limit opens one
// for each lane, so its store takes a small table: a table of the default size is held whole in memory,
// and dozens of them take gigabytes.
func device(t *testing.T, a account, rules testRules, n byte) *Log {
	db, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil).WithMemTableSize(8 << 20))
	if err != nil {
		t.Fatal(err)
	}
	st := storage.NewBadgerStorage(db)
	t.Cleanup(st.Close)
	l := New(st, a.pub, func(b []byte) ([]byte, error) { return ed25519.Sign(a.priv, b), nil })
	l.SetGroupRules(rules)
	l.SetLane(func() []byte { return bytes.Repeat([]byte{n}, laneLen) })
	return l
}

// catchUp lets to pull everything it lacks of c from what from holds.
func catchUp(t *testing.T, from, to *Log, fromID, toID account, c Conv) {
	t.Helper()
	groups := func(id ConvID) (Conv, bool) { return c, id == c.ID }
	queue := []*Sync{to.Want(c)}
	for i := 0; len(queue) > 0; i++ {
		if i > 15 {
			t.Fatal("the comparison does not end")
		}
		replies := from.HandleSync(toID.id, queue[0], groups)
		queue = queue[1:]
		for _, r := range replies {
			queue = append(queue, to.HandleSync(fromID.id, r, groups)...)
		}
	}
}

func noForks(t *testing.T, name string, l *Log, c Conv) {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	m := l.loadMeta(l.bc(c.ID), c)
	if len(m.Forks) != 0 || len(m.ChainForks) != 0 {
		t.Fatalf("%s sees a fork: %v %v", name, m.Forks, m.ChainForks)
	}
}

// Two devices of one account write at once, 50 events each: the third node and both devices end up
// with the same log, with no forks.
func twoDevicesWriteAtOnce(t *testing.T, c Conv, one, two, third *Log, x, y account, first [][]byte) {
	t.Helper()
	for _, l := range []*Log{one, two, third} {
		ingestAll(l, c, first)
	}
	var a, b [][]byte
	for i := 0; i < 50; i++ {
		r, _ := say(t, one, c, fmt.Sprintf("one %d", i))
		a = append(a, r)
		r, _ = say(t, two, c, fmt.Sprintf("two %d", i))
		b = append(b, r)
	}
	if e := decoded(t, a[0]); e.Seq != 1 || len(e.Lane) != laneLen {
		t.Fatalf("the first event of a lane: seq %d, lane %x", e.Seq, e.Lane)
	}
	for i := range a {
		ingest(t, third, c, a[i], b[i])
	}
	catchUp(t, third, one, y, x, c)
	catchUp(t, third, two, y, x, c)
	for name, l := range map[string]*Log{"the first device": one, "the second device": two, "the third node": third} {
		got := texts(t, l, c)
		for i := 0; i < 50; i++ {
			if !got[fmt.Sprintf("one %d", i)] || !got[fmt.Sprintf("two %d", i)] {
				t.Fatalf("%s lacks message %d", name, i)
			}
		}
		noForks(t, name, l, c)
		if !bytes.Equal(l.Digest(c), third.Digest(c)) {
			t.Fatalf("%s: the version vectors differ", name)
		}
		if n := l.AuthorSeq(c, x.id); n < 50 {
			t.Fatalf("%s: the account's sequence is %d", name, n)
		}
	}
}

func TestTwoDevicesWriteAGroupAtOnce(t *testing.T) {
	f, x := newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("lanes")
	lf := groupReplica(t, f, rules)
	first := [][]byte{member(t, lf, c, roster(f, "owner", x, "member"))}
	twoDevicesWriteAtOnce(t, c, device(t, x, rules, 1), device(t, x, rules, 2), lf, x, f, first)
}

func TestTwoDevicesWriteADirectChatAtOnce(t *testing.T) {
	x, p := newAccount(t), newAccount(t)
	c := DM(x.id, p.id)
	one, two, third := device(t, x, testRules{}, 1), device(t, x, testRules{}, 2), replica(t, p)
	for i, l := range []*Log{one, two} {
		for j := 0; j < 50; j++ {
			r, _ := say(t, l, c, fmt.Sprintf("%d %d", i, j))
			ingest(t, third, DM(p.id, x.id), r)
		}
	}
	pump(t, one, third, x.id, p.id, c)
	pump(t, two, third, x.id, p.id, c)
	pump(t, one, third, x.id, p.id, c)
	for _, l := range []*Log{one, two} {
		if len(texts(t, l, c)) != 100 || !bytes.Equal(l.Digest(c), third.Digest(DM(p.id, x.id))) {
			t.Fatalf("the replicas differ: %d messages", len(texts(t, l, c)))
		}
		noForks(t, "a device", l, c)
	}
	noForks(t, "the peer", third, DM(p.id, x.id))
}

// An account that gets its second device goes on in a lane: what it wrote without one stays and is
// read, and the new lane continues the chain.
func TestALaneContinuesAChainWrittenWithoutOne(t *testing.T) {
	f, x := newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("lanes-after")
	lf, lx := groupReplica(t, f, rules), groupReplica(t, x, rules)
	ingest(t, lx, c, member(t, lf, c, roster(f, "owner", x, "member")))
	old, _ := say(t, lx, c, "before")
	lx.SetLane(func() []byte { return bytes.Repeat([]byte{1}, laneLen) })
	now, _ := say(t, lx, c, "after")
	e, o := decoded(t, now), decoded(t, old)
	h := hashOf(o)
	if len(o.Lane) != 0 || e.Seq != 1 || !bytes.Equal(e.Prev, h[:]) {
		t.Fatalf("lane %x, seq %d, prev %x", o.Lane, e.Seq, e.Prev)
	}
	ingest(t, lf, c, old, now)
	if got := texts(t, lf, c); !got["before"] || !got["after"] {
		t.Fatalf("read %v", got)
	}
	noForks(t, "the reader", lf, c)

	e.Lane = bytes.Repeat([]byte{9}, laneLen)
	forged, err := Encode(e)
	if err == nil {
		if _, _, err = Decode(forged); err == nil {
			t.Fatal("the lane is not signed")
		}
	}
}

// What a moderator saw of a member covers every lane of theirs: a removal keeps what was written
// before it on both devices, and a timeout and a closing do the same.
func TestWhatWasSeenCoversEveryLane(t *testing.T) {
	for _, how := range []string{"remove", "timeout", "close"} {
		t.Run(how, func(t *testing.T) {
			f, x := newAccount(t), newAccount(t)
			rules := testRules{founder: f.id}
			c := Group("lanes-" + how)
			lf := groupReplica(t, f, rules)
			all := [][]byte{member(t, lf, c, roster(f, "owner", x, "member"))}
			one, two := device(t, x, rules, 1), device(t, x, rules, 2)
			ingestAll(one, c, all)
			ingestAll(two, c, all)
			for i, l := range []*Log{one, two} {
				for j := 0; j <= i; j++ {
					r, _ := say(t, l, c, fmt.Sprintf("seen %d %d", i, j))
					ingest(t, lf, c, r)
					all = append(all, r)
				}
			}
			var act []byte
			var err error
			switch how {
			case "remove":
				act = member(t, lf, c, &MemberBody{Action: MemberRemove, Member: x.pub})
			case "timeout":
				act, _, err = lf.AppendTimeout(c, x.pub, time.Now().Unix()+3600, lf.AuthorSeq(c, x.id))
			case "close":
				act, _, err = lf.AppendClose(c)
			}
			if err != nil {
				t.Fatal(err)
			}
			late1, _ := say(t, one, c, "late one")
			late2, _ := say(t, two, c, "late two")
			// a newcomer gets the same, whether the act comes after the events or before them
			events := append(append([][]byte(nil), all[1:]...), late1, late2)
			for _, order := range [][][]byte{
				append(append([][]byte{all[0]}, events...), act),
				append([][]byte{all[0], act}, events...),
			} {
				fresh := groupReplica(t, newAccount(t), rules)
				ingestAll(fresh, c, order)
				fresh.RebuildIfNeeded(c)
				got := texts(t, fresh, c)
				if !got["seen 0 0"] || !got["seen 1 0"] || !got["seen 1 1"] || got["late one"] || got["late two"] {
					t.Fatalf("%s: %v", how, got)
				}
			}
		})
	}
}

// A message written on the second device is deleted like any other, and its body goes.
func TestDeletingAMessageOfALane(t *testing.T) {
	x, p := newAccount(t), newAccount(t)
	c := DM(x.id, p.id)
	one, two := device(t, x, testRules{}, 1), device(t, x, testRules{}, 2)
	m1, _ := say(t, one, c, "from the first")
	m2, id := say(t, two, c, "from the second")
	ingest(t, one, c, m2)
	ingest(t, two, c, m1)
	del, _, err := one.AppendDelete(c, id)
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, two, c, del)
	for _, l := range []*Log{one, two} {
		if got := texts(t, l, c); got["from the second"] || !got["from the first"] {
			t.Fatalf("%v", got)
		}
		for _, raw := range mustFind(t, l, bs(pfxEvent+l.bc(c.ID)+"/")) {
			if bytes.Contains(raw, []byte("from the second")) {
				t.Fatal("the body of the deleted message is still stored")
			}
		}
	}
}

// lanePoll is a group with a poll and the two devices of one of its members.
func lanePoll(t *testing.T, name string) (w *pollWorld, one, two *Log, poll EventID) {
	t.Helper()
	w = newPollWorld(t, name)
	_, poll = w.post(t, false)
	rules := testRules{founder: w.f.id}
	one, two = device(t, w.x, rules, 1), device(t, w.x, rules, 2)
	ingestAll(one, w.c, w.lf.Export(w.c, 1<<30))
	ingestAll(two, w.c, w.lf.Export(w.c, 1<<30))
	return w, one, two, poll
}

func vote(t *testing.T, l *Log, c Conv, poll EventID, option uint32) []byte {
	t.Helper()
	raw, _, err := l.AppendPollVote(c, poll, []uint32{option})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Two devices of one account vote in turn: a vote takes the body only from the earlier one of its own
// lane, and whatever the order of arrival the newest vote counts.
func TestAVoteReplacesTheOneOfItsOwnLane(t *testing.T) {
	w, one, two, poll := lanePoll(t, "lane-votes")
	var votes [][]byte
	for i, l := range []*Log{one, two, one, two} {
		raw := vote(t, l, w.c, poll, uint32(i%3))
		votes = append(votes, raw)
		ingest(t, one, w.c, raw)
		ingest(t, two, w.c, raw)
	}
	ingestAll(w.ly, w.c, votes)
	ingestAll(w.ls, w.c, [][]byte{votes[3], votes[2], votes[1], votes[0]})
	for name, l := range map[string]*Log{"one": one, "two": two, "in order": w.ly, "newest first": w.ls} {
		if full, tomb := bodies(t, l, w.c, KindPollVote); full != 2 || tomb != 2 {
			t.Fatalf("%s: bodies %d, tombstones %d", name, full, tomb)
		}
		if !eq(counts(t, l, w.c, poll), 1, 0, 0) {
			t.Fatalf("%s: counts %v", name, counts(t, l, w.c, poll))
		}
		if string(l.Digest(w.c)) != string(w.ly.Digest(w.c)) {
			t.Fatalf("%s: the digest differs", name)
		}
	}
}

// A higher number in another lane replaces nothing: the newest vote of a lane handed over without its
// body is asked for again.
func TestAnotherLaneDoesNotConfirmATombstone(t *testing.T) {
	w, one, two, poll := lanePoll(t, "lane-bare")
	var votes [][]byte
	for i := 0; i < 3; i++ {
		votes = append(votes, vote(t, two, w.c, poll, 1))
	}
	ingestAll(one, w.c, votes)
	last := vote(t, one, w.c, poll, 2)
	honest, victim := w.lf, w.ly
	ingestAll(honest, w.c, append(append([][]byte(nil), votes...), last))
	ingestAll(victim, w.c, append(append([][]byte(nil), votes...), tombstoneOf(t, last)))
	if string(honest.Digest(w.c)) == string(victim.Digest(w.c)) {
		t.Fatal("the digest says nothing is lacking")
	}
	catchUp(t, honest, victim, w.f, w.y, w.c)
	if !eq(counts(t, victim, w.c, poll), 0, 0, 1) || string(honest.Digest(w.c)) != string(victim.Digest(w.c)) {
		t.Fatalf("counts %v", counts(t, victim, w.c, poll))
	}
}

// A deletion takes the bodies of the edits of every lane.
func TestADeletionTakesTheEditsOfEveryLane(t *testing.T) {
	x, p := newAccount(t), newAccount(t)
	c := DM(x.id, p.id)
	one, two := device(t, x, testRules{}, 1), device(t, x, testRules{}, 2)
	msg, id := say(t, one, c, "draft")
	ingest(t, two, c, msg)
	e1, _, err := one.AppendEdit(c, id, "secret from one")
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, two, c, e1)
	e2, _, err := two.AppendEdit(c, id, "secret from two")
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, one, c, e2)
	del, _, err := two.AppendDelete(c, id)
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, one, c, del)
	for _, l := range []*Log{one, two} {
		for _, raw := range mustFind(t, l, bs(pfxEvent+l.bc(c.ID)+"/")) {
			if bytes.Contains(raw, []byte("secret")) {
				t.Fatal("the body of an edit of a deleted message is still stored")
			}
		}
	}
}

// A member with more than sixteen lanes loses nothing of any of them: a timeout and a removal name the last event of
// each, through a rebuild too.
func TestTheTwentiethLaneSurvivesATimeoutAndARemoval(t *testing.T) {
	for _, how := range []string{"remove", "demote", "timeout"} {
		t.Run(how, func(t *testing.T) {
			f, x := newAccount(t), newAccount(t)
			rules := testRules{founder: f.id}
			c := Group("lane-twenty-" + how)
			lf := groupReplica(t, f, rules)
			role := "member"
			if how == "demote" {
				role = "admin"
			}
			first := member(t, lf, c, roster(f, "owner", x, role))
			events := [][]byte{first}
			for n := 1; n <= maxLane; n++ {
				d := device(t, x, rules, byte(n))
				ingestAll(d, c, [][]byte{first})
				r, _ := say(t, d, c, fmt.Sprintf("lane %d", n))
				ingest(t, lf, c, r)
				events = append(events, r)
			}
			var act []byte
			var err error
			switch how {
			case "remove":
				act = member(t, lf, c, &MemberBody{Action: MemberRemove, Member: x.pub})
			case "demote":
				act = member(t, lf, c, &MemberBody{Action: MemberRole, Member: x.pub, Role: "subscriber"})
			case "timeout":
				act, _, err = lf.AppendTimeout(c, x.pub, time.Now().Unix()+3600, lf.AuthorSeq(c, x.id))
			}
			if err != nil {
				t.Fatal(err)
			}
			fresh := groupReplica(t, newAccount(t), rules)
			ingestAll(fresh, c, append([][]byte{first, act}, events[1:]...))
			if _, err := fresh.rebuildForTest(c); err != nil {
				t.Fatal(err)
			}
			for _, l := range []*Log{lf, fresh} {
				got := texts(t, l, c)
				for n := 1; n <= maxLane; n++ {
					if !got[fmt.Sprintf("lane %d", n)] {
						t.Fatalf("%s: the message of lane %d is gone", how, n)
					}
				}
			}
		})
	}
}

// A role definition that takes a right keeps what a holder did with it on every device before it was taken.
func TestADefinitionKeepsWhatEveryLaneHadDone(t *testing.T) {
	f, x, y, z := newAccount(t), newAccount(t), newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("lanes-define")
	lf := groupReplica(t, f, rules)
	all := [][]byte{member(t, lf, c, roster(f, "owner", x, "admin", y, "member", z, "member"))}
	one, two := device(t, x, rules, 1), device(t, x, rules, 2)
	ingestAll(one, c, all)
	ingestAll(two, c, all)
	for _, act := range []struct {
		l      *Log
		target account
	}{{one, y}, {two, z}} {
		raw := member(t, act.l, c, &MemberBody{Action: MemberBan, Member: act.target.pub})
		ingest(t, lf, c, raw)
		all = append(all, raw)
	}
	def := member(t, lf, c, &MemberBody{Action: MemberDefine, Def: &RoleDef{Id: "admin", Perms: PermSend}})
	fresh := groupReplica(t, newAccount(t), rules)
	ingestAll(fresh, c, append(all, def))
	fresh.RebuildIfNeeded(c)
	if got := len(fresh.Banned(c)); got != 2 {
		t.Fatalf("banned %d: what one device had done is undone", got)
	}
}
