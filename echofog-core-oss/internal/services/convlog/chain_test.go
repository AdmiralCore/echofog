package convlog

import (
	"bytes"
	"fmt"
	"testing"

	"google.golang.org/protobuf/proto"
)

// forgeOn signs any event of a's that names after (nil: nothing) as the one before it.
func forgeOn(t *testing.T, a account, c Conv, kind uint32, seq, lamport uint64, after []byte, body proto.Message) []byte {
	t.Helper()
	e := &Event{Conv: c.ID[:], Author: a.pub, Seq: seq, Lamport: lamport, TsMs: 1, Kind: kind, Body: encodeBody(body)}
	if after != nil {
		e.Prev = fullHash(t, after)
	}
	if err := Sign(e, func(m []byte) ([]byte, error) { return signWith(a, m), nil }); err != nil {
		t.Fatal(err)
	}
	raw, err := Encode(e)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func decoded(t *testing.T, raw []byte) *Event {
	t.Helper()
	e, _, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func fullHash(t *testing.T, raw []byte) []byte {
	t.Helper()
	h := hashOf(decoded(t, raw))
	return h[:]
}

func seenOf(t *testing.T, raw []byte) [][]byte {
	t.Helper()
	var b MemberBody
	if err := proto.Unmarshal(decoded(t, raw).Body, &b); err != nil {
		t.Fatal(err)
	}
	return b.Seen
}

// A log's own events form a chain: each names the one before it, in the signed part, and the copy
// without its body still does.
func TestEveryEventNamesTheOneBeforeIt(t *testing.T) {
	f, x := newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-chain")
	lf, lx := groupReplica(t, f, rules), groupReplica(t, x, rules)
	r := member(t, lf, c, roster(f, "owner", x, "member"))
	ingest(t, lx, c, r)
	one, _ := say(t, lx, c, "one")
	two, _ := say(t, lx, c, "two")
	if p := decoded(t, one).Prev; len(p) != 0 {
		t.Fatalf("the first event names %x", p)
	}
	if !bytes.Equal(decoded(t, two).Prev, fullHash(t, one)) {
		t.Fatalf("the second event names %x, want the first", decoded(t, two).Prev)
	}
	if got := decoded(t, bodyless(t, two)).Prev; !bytes.Equal(got, fullHash(t, one)) {
		t.Fatalf("the bodyless copy lost its link: %x", got)
	}
	moved := proto.Clone(decoded(t, two)).(*Event)
	moved.Prev = nil
	raw, err := Encode(moved)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Decode(raw); err == nil {
		t.Fatal("the link is not signed")
	}
}

// A removal, a ban and a role change name the heads of the target's chain.
func TestARemovalNamesWhatItsActorSaw(t *testing.T) {
	for name, body := range map[string]*MemberBody{
		"removal": {Action: MemberRemove}, "ban": {Action: MemberBan}, "demotion": {Action: MemberRole, Role: "member"},
	} {
		t.Run(name, func(t *testing.T) {
			f, a := newAccount(t), newAccount(t)
			rules := testRules{founder: f.id}
			c := Group("g-seen-" + name)
			lf, la := groupReplica(t, f, rules), groupReplica(t, a, rules)
			r := member(t, lf, c, roster(f, "owner", a, "admin"))
			ingest(t, la, c, r)
			one, _ := say(t, la, c, "one")
			two, _ := say(t, la, c, "two")
			ingest(t, lf, c, one, two)
			body.Member = a.pub
			got := seenOf(t, member(t, lf, c, body))
			if len(got) != 1 || !bytes.Equal(got[0], fullHash(t, two)) {
				t.Fatalf("seen=%x, want the second message", got)
			}
		})
	}
}

// Whoever had signed nothing when removed signs nothing that counts afterwards.
func TestARemovalOfSomebodyWhoHadSignedNothingCutsEverything(t *testing.T) {
	f, a, x := newAccount(t), newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-empty-seen")
	lf := groupReplica(t, f, rules)
	r := member(t, lf, c, roster(f, "owner", a, "admin", x, "member"))
	ban := member(t, lf, c, &MemberBody{Action: MemberBan, Member: a.pub})
	if got := seenOf(t, ban); len(got) != 0 {
		t.Fatalf("seen=%x of somebody who signed nothing", got)
	}
	early := lamportOf(t, r) + 1
	msg := forgeOn(t, a, c, KindMsg, 1, early, nil, &MsgBody{Text: "from the past"})
	kick := forgeOn(t, a, c, KindMember, 2, early, msg, &MemberBody{Action: MemberBan, Member: x.pub})
	l, got := converge(t, rules, c, newAccount(t), []account{f, a, x}, [][]byte{r, ban, msg, kick})
	if texts(t, l, c)["from the past"] || !l.Participant(c, x.id) {
		t.Fatalf("the banned one still acts:\n%s", got)
	}
}

// The removed one cannot take back what they did before by signing something else: under the old
// number, as a branch beside the old event, or after the last one the remover saw.
func TestWhatTheRemovedSignsAfterwardsLiftsNothing(t *testing.T) {
	for name, forge := range map[string]func(t *testing.T, a, y account, c Conv, banned []byte, at uint64) []byte{
		"a second event under the old number": func(t *testing.T, a, y account, c Conv, _ []byte, at uint64) []byte {
			return forgeOn(t, a, c, KindMember, 1, at, nil, &MemberBody{Action: MemberUnban, Member: y.pub})
		},
		"a new number, branching off before": func(t *testing.T, a, y account, c Conv, _ []byte, at uint64) []byte {
			return forgeOn(t, a, c, KindMember, 7, at, nil, &MemberBody{Action: MemberUnban, Member: y.pub})
		},
		"a new number after the last seen": func(t *testing.T, a, y account, c Conv, banned []byte, at uint64) []byte {
			return forgeOn(t, a, c, KindMember, 2, at, banned, &MemberBody{Action: MemberUnban, Member: y.pub})
		},
	} {
		t.Run(name, func(t *testing.T) {
			f, a, y := newAccount(t), newAccount(t), newAccount(t)
			rules := testRules{founder: f.id}
			c := Group("g-undo-" + name)
			lf, la := groupReplica(t, f, rules), groupReplica(t, a, rules)
			r := member(t, lf, c, roster(f, "owner", a, "admin", y, "member"))
			ingest(t, la, c, r)
			banned := member(t, la, c, &MemberBody{Action: MemberBan, Member: y.pub})
			ingest(t, lf, c, banned)
			talk, _ := say(t, lf, c, "talk")
			more, _ := say(t, lf, c, "more talk")
			ban := member(t, lf, c, &MemberBody{Action: MemberBan, Member: a.pub})
			// placed after the old ban of y and before the ban of a
			undo := forge(t, a, y, c, banned, lamportOf(t, banned)+1)
			join := member(t, lf, c, &MemberBody{Action: MemberJoin, Member: y.pub})
			l, got := converge(t, rules, c, newAccount(t), []account{f, a, y}, [][]byte{r, banned, talk, more, ban, undo, join})
			if l.Participant(c, y.id) || lf.Participant(c, y.id) {
				t.Fatalf("the removed one lifted their own ban:\n%s", got)
			}
		})
	}
}

// Of two events that name one predecessor only the branch the remover saw counts. While nothing
// cuts the author both do, and the author is marked.
func TestOnlyTheSeenBranchOfAForkCounts(t *testing.T) {
	f, x := newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-fork")
	lf, lx := groupReplica(t, f, rules), groupReplica(t, x, rules)
	r := member(t, lf, c, roster(f, "owner", x, "member"))
	ingest(t, lx, c, r)
	one, _ := say(t, lx, c, "one")
	two, _ := say(t, lx, c, "two")
	ingest(t, lf, c, one, two)
	other := forgeOn(t, x, c, KindMsg, 3, lamportOf(t, two), one, &MsgBody{Text: "the other branch"})

	l, got := converge(t, rules, c, newAccount(t), []account{f, x}, [][]byte{r, one, two, other})
	if !texts(t, l, c)["two"] || !texts(t, l, c)["the other branch"] {
		t.Fatalf("without a cut both branches count:\n%s", got)
	}
	if meta, _ := l.Meta(c); len(meta.Forks) == 0 {
		t.Fatal("a fork of the chain is not marked")
	}

	ban := member(t, lf, c, &MemberBody{Action: MemberBan, Member: x.pub})
	l, got = converge(t, rules, c, newAccount(t), []account{f, x}, [][]byte{r, one, two, other, ban})
	if m := texts(t, l, c); !m["one"] || !m["two"] || m["the other branch"] {
		t.Fatalf("after the ban:\n%s", got)
	}
}

// A remover who saw both branches names both heads, and both stay.
func TestEveryHeadTheRemoverHoldsIsSeen(t *testing.T) {
	f, x := newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-heads")
	lf := groupReplica(t, f, rules)
	r := member(t, lf, c, roster(f, "owner", x, "member"))
	one := forgeOn(t, x, c, KindMsg, 1, 3, nil, &MsgBody{Text: "one"})
	left := forgeOn(t, x, c, KindMsg, 2, 4, one, &MsgBody{Text: "left"})
	right := forgeOn(t, x, c, KindMsg, 3, 4, one, &MsgBody{Text: "right"})
	ingest(t, lf, c, one, left, right)
	ban := member(t, lf, c, &MemberBody{Action: MemberBan, Member: x.pub})
	if got := seenOf(t, ban); len(got) != 2 {
		t.Fatalf("%d heads named, want 2", len(got))
	}
	l, got := converge(t, rules, c, newAccount(t), []account{f, x}, [][]byte{r, one, left, right, ban})
	if m := texts(t, l, c); !m["one"] || !m["left"] || !m["right"] {
		t.Fatalf("a seen branch is gone:\n%s", got)
	}
}

// No more than sixteen heads are named, the highest numbers first; a body with more is refused.
func TestSeenIsAtMostSixteenHeads(t *testing.T) {
	f, x, y := newAccount(t), newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-many-heads")
	lf := groupReplica(t, f, rules)
	member(t, lf, c, roster(f, "owner", x, "member", y, "member"))
	var heads [][]byte
	for i := 1; i <= 20; i++ {
		m := forgeOn(t, x, c, KindMsg, uint64(i), 3, nil, &MsgBody{Text: fmt.Sprint("head ", i)})
		ingest(t, lf, c, m)
		heads = append(heads, m)
	}
	seen := seenOf(t, member(t, lf, c, &MemberBody{Action: MemberRemove, Member: x.pub}))
	if len(seen) != 16 || !bytes.Equal(seen[0], fullHash(t, heads[19])) || !bytes.Equal(seen[15], fullHash(t, heads[4])) {
		t.Fatalf("%d heads named", len(seen))
	}
	long := &MemberBody{Action: MemberRemove, Member: y.pub}
	for i := 0; i < 17; i++ {
		long.Seen = append(long.Seen, fullHash(t, heads[i]))
	}
	ingest(t, lf, c, member(t, lf, c, long))
	if !lf.Participant(c, y.id) {
		t.Fatal("a removal naming seventeen heads took effect")
	}
}

// What lies behind a link that has not arrived counts once it arrives.
func TestALateLinkCompletesThePast(t *testing.T) {
	f, x := newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-late-link")
	lf, lx := groupReplica(t, f, rules), groupReplica(t, x, rules)
	r := member(t, lf, c, roster(f, "owner", x, "member"))
	ingest(t, lx, c, r)
	one, _ := say(t, lx, c, "one")
	two, _ := say(t, lx, c, "two")
	three, _ := say(t, lx, c, "three")
	ingest(t, lf, c, one, two, three)
	ban := member(t, lf, c, &MemberBody{Action: MemberBan, Member: x.pub})

	l := groupReplica(t, newAccount(t), rules)
	ingestAll(l, c, [][]byte{r, ban, one, three})
	l.RebuildIfNeeded(c)
	if m := texts(t, l, c); !m["three"] || m["one"] {
		t.Fatalf("before the link: %v", m)
	}
	_, _, _ = l.Ingest(c, two)
	l.RebuildIfNeeded(c)
	if m := texts(t, l, c); !m["one"] || !m["two"] || !m["three"] {
		t.Fatalf("after the link: %v", m)
	}
}

// A deleted message's bodyless copy keeps the chain behind it.
func TestADeletedMessageKeepsTheChain(t *testing.T) {
	f, x := newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-deleted-link")
	lf, lx := groupReplica(t, f, rules), groupReplica(t, x, rules)
	r := member(t, lf, c, roster(f, "owner", x, "member"))
	ingest(t, lx, c, r)
	one, _ := say(t, lx, c, "one")
	two, id := say(t, lx, c, "two")
	three, _ := say(t, lx, c, "three")
	ingest(t, lf, c, one, two, three)
	del, _, err := lf.AppendDelete(c, id)
	if err != nil {
		t.Fatal(err)
	}
	ban := member(t, lf, c, &MemberBody{Action: MemberBan, Member: x.pub})
	l, got := converge(t, rules, c, newAccount(t), []account{f, x}, [][]byte{r, one, bodyless(t, two), three, del, ban})
	if m := texts(t, l, c); !m["one"] || !m["three"] || m["two"] {
		t.Fatalf("around the deleted message:\n%s", got)
	}
}

// A role change that takes rights away: what the demoted one did and the actor had not seen cannot
// be placed back before it. Their messages are theirs.
func TestADemotedAdminCannotBackdate(t *testing.T) {
	f, a, x := newAccount(t), newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-demoted")
	lf, la := groupReplica(t, f, rules), groupReplica(t, a, rules)
	r := member(t, lf, c, roster(f, "owner", a, "admin", x, "member"))
	ingest(t, la, c, r)
	hi, _ := say(t, la, c, "while admin")
	ingest(t, lf, c, hi)
	down := member(t, lf, c, &MemberBody{Action: MemberRole, Member: a.pub, Role: "member"})
	early := lamportOf(t, hi)
	ban := forgeOn(t, a, c, KindMember, 2, early, hi, &MemberBody{Action: MemberBan, Member: x.pub})
	late := forgeOn(t, a, c, KindMsg, 3, early, ban, &MsgBody{Text: "unseen words"})
	l, got := converge(t, rules, c, newAccount(t), []account{f, a, x}, [][]byte{r, hi, down, ban, late})
	if !l.Participant(c, x.id) || !texts(t, l, c)["unseen words"] || !texts(t, l, c)["while admin"] {
		t.Fatalf("after the demotion:\n%s", got)
	}
}

// Somebody removed and let in again, who may have wiped their copy and lost the head of their
// chain, starts a new one at the join that lets them in. What they write from then on counts; what
// they sign "from the past" does not.
func TestAReadmittedMemberStartsAChainAtTheirAdmission(t *testing.T) {
	for _, kept := range []bool{false, true} {
		for _, action := range []uint32{MemberRemove, MemberBan} {
			t.Run(fmt.Sprintf("action %d, copy kept %v", action, kept), func(t *testing.T) {
				f, a, y, z := newAccount(t), newAccount(t), newAccount(t), newAccount(t)
				rules := testRules{founder: f.id}
				c := Group(fmt.Sprintf("g-readmit-%d-%v", action, kept))
				lf, la := groupReplica(t, f, rules), groupReplica(t, a, rules)
				r := member(t, lf, c, roster(f, "owner", a, "admin", y, "member", z, "member"))
				ingest(t, la, c, r)
				old, _ := say(t, la, c, "before")
				ingest(t, lf, c, old)
				rm := member(t, lf, c, &MemberBody{Action: action, Member: a.pub})
				all := [][]byte{r, old, rm}
				if action == MemberBan {
					all = append(all, member(t, lf, c, &MemberBody{Action: MemberUnban, Member: a.pub}))
				}
				join := member(t, lf, c, &MemberBody{Action: MemberJoin, Member: a.pub, Role: "admin"})
				all = append(all, join)
				again := la
				if !kept {
					again = groupReplica(t, a, rules) // the row is gone: nothing of the old chain
				}
				ingestAll(again, c, all)
				again.RebuildIfNeeded(c)
				hello, _ := say(t, again, c, "back again")
				if !bytes.Equal(decoded(t, hello).Prev, fullHash(t, join)) {
					t.Fatalf("the first event after the admission names %x", decoded(t, hello).Prev)
				}
				more, _ := say(t, again, c, "and on")
				if !bytes.Equal(decoded(t, more).Prev, fullHash(t, hello)) {
					t.Fatalf("the second event after the admission names %x", decoded(t, more).Prev)
				}
				ban := member(t, again, c, &MemberBody{Action: MemberBan, Member: y.pub})
				// from the past: continuing the old chain, and anchored on the admission but placed before it
				stale := forgeOn(t, a, c, KindMember, 9, lamportOf(t, old)+1, old, &MemberBody{Action: MemberRemove, Member: z.pub})
				staleMsg := forgeOn(t, a, c, KindMsg, 10, lamportOf(t, old)+1, old, &MsgBody{Text: "from the past"})
				early := forgeOn(t, a, c, KindMsg, 11, lamportOf(t, old)+1, join, &MsgBody{Text: "placed before the admission"})
				all = append(all, hello, more, ban, stale, staleMsg, early)
				l, got := converge(t, rules, c, newAccount(t), []account{f, a, y, z}, all)
				m := texts(t, l, c)
				if !l.Participant(c, a.id) || !m["before"] || !m["back again"] || !m["and on"] || l.Participant(c, y.id) {
					t.Fatalf("what the member does after coming back:\n%s", got)
				}
				if m["from the past"] || m["placed before the admission"] || !l.Participant(c, z.id) {
					t.Fatalf("an event from the past counts:\n%s", got)
				}
				// removed once more, with the new chain seen: everything shown stays
				ingestAll(lf, c, [][]byte{hello, more, ban})
				lf.RebuildIfNeeded(c)
				twice := member(t, lf, c, &MemberBody{Action: MemberBan, Member: a.pub})
				l, got = converge(t, rules, c, newAccount(t), []account{f, a, y, z}, append(all, twice))
				m = texts(t, l, c)
				if !m["before"] || !m["back again"] || !m["and on"] || m["from the past"] || m["placed before the admission"] || l.Participant(c, y.id) {
					t.Fatalf("after the second removal:\n%s", got)
				}
			})
		}
	}
}

// Whoever left comes back by their own join, which continues their chain; a copy that is gone
// starts a new one at that join.
func TestAChainGoesOnThroughOnesOwnJoin(t *testing.T) {
	f, x := newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-own-join-chain")
	lf, lx := groupReplica(t, f, rules), groupReplica(t, x, rules)
	r := member(t, lf, c, roster(f, "owner", x, "member"))
	ingest(t, lx, c, r)
	old, _ := say(t, lx, c, "old")
	ingest(t, lf, c, old)
	rm := member(t, lf, c, &MemberBody{Action: MemberRemove, Member: x.pub})
	again := groupReplica(t, x, rules)
	ingestAll(again, c, [][]byte{r, rm})
	back := member(t, again, c, &MemberBody{Action: MemberJoin, Member: x.pub})
	hello, _ := say(t, again, c, "back")
	if !bytes.Equal(decoded(t, hello).Prev, fullHash(t, back)) {
		t.Fatalf("after the own join: %x", decoded(t, hello).Prev)
	}
	l, got := converge(t, rules, c, newAccount(t), []account{f, x}, [][]byte{r, old, rm, back, hello})
	if m := texts(t, l, c); !l.Participant(c, x.id) || !m["old"] || !m["back"] {
		t.Fatalf("after coming back:\n%s", got)
	}
}
