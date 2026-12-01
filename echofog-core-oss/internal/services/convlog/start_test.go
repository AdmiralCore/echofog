package convlog

import (
	"bytes"
	"sort"
	"strings"
	"testing"
)

const startTS = 5

// startedGroup is a group whose rules commit to its start (the founder alone, as owner), with o let
// in as an admin and x as a member.
func startedGroup(t *testing.T, name string) (rules testRules, c Conv, f, o, x account, lf *Log, all [][]byte) {
	t.Helper()
	f, o, x = newAccount(t), newAccount(t), newAccount(t)
	c = Group(name)
	body := roster(f, "owner")
	rules = testRules{founder: f.id, start: StartCommit(f.pub, 1, 1, startTS, encodeBody(body))}
	lf = groupReplica(t, f, rules)
	start := forgeDated(t, f, c, 1, 1, startTS, body)
	ingest(t, lf, c, start)
	joinO := member(t, lf, c, &MemberBody{Action: MemberJoin, Member: o.pub, Role: "admin"})
	joinX := member(t, lf, c, &MemberBody{Action: MemberJoin, Member: x.pub, Role: "member"})
	all = [][]byte{start, joinO, joinX}
	return
}

func roleOf(l *Log, c Conv, a account) string {
	for _, m := range l.Members(c) {
		if m.Peer == a.id {
			return m.Role.Name
		}
	}
	return ""
}

// A second roster, whatever its number and however its id was picked, takes nothing: not even one
// the creator's own key signs.
func TestNoSecondStartTakesTheGroup(t *testing.T) {
	for _, tc := range []struct {
		name    string
		seq     uint64
		lamport uint64
	}{
		{"a new number", 9, 1},
		{"the number of the start", 1, 1},
		{"a later clock", 9, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rules, c, f, o, x, lf, all := startedGroup(t, "g-takeover-"+tc.name)
			puppet := newAccount(t)
			_, startID, _ := Decode(all[0])
			var forged []byte
			for ts := int64(startTS + 1); ; ts++ {
				forged = forgeDated(t, f, c, tc.seq, tc.lamport, ts, roster(f, "owner", puppet, "owner"))
				if _, id, _ := Decode(forged); tc.lamport > 1 || id.String() < startID.String() {
					break
				}
			}
			l, got := converge(t, rules, c, newAccount(t), []account{f, o, x, puppet}, append(all, forged))
			_, _, _ = lf.Ingest(c, forged)
			lf.RebuildIfNeeded(c)
			for _, copyOf := range []*Log{l, lf} {
				if roleOf(copyOf, c, f) != "owner" || roleOf(copyOf, c, o) != "admin" || roleOf(copyOf, c, x) != "member" ||
					copyOf.Participant(c, puppet.id) {
					t.Fatalf("the second roster took the group: f=%q o=%q x=%q\n%s",
						roleOf(copyOf, c, f), roleOf(copyOf, c, o), roleOf(copyOf, c, x), got)
				}
			}
		})
	}
}

// Ownership does not move: neither a role change nor a join gives it, wherever on a branch of the
// owner's chain it is signed. The fork is marked. Raising to admin and demoting stay.
func TestOwnershipDoesNotMove(t *testing.T) {
	rules, c, f, o, x, lf, all := startedGroup(t, "g-no-transfer")
	last := all[len(all)-1]
	puppet := newAccount(t)
	one := forgeOn(t, f, c, KindMember, 4, lamportOf(t, last)+1, last,
		&MemberBody{Action: MemberRole, Member: o.pub, Role: "owner"})
	two := forgeOn(t, f, c, KindMember, 5, lamportOf(t, last)+1, last,
		&MemberBody{Action: MemberJoin, Member: puppet.pub, Role: "owner"})
	l, got := converge(t, rules, c, newAccount(t), []account{f, o, x, puppet}, append(all, one, two))
	if roleOf(l, c, f) != "owner" || roleOf(l, c, o) != "admin" || l.Participant(c, puppet.id) {
		t.Fatalf("ownership moved:\n%s", got)
	}
	if !l.ChainForked(c, f.id) || l.ChainForked(c, o.id) {
		t.Fatal("the fork of the owner's chain is not marked")
	}
	raise := member(t, lf, c, &MemberBody{Action: MemberRole, Member: x.pub, Role: "admin"})
	down := member(t, lf, c, &MemberBody{Action: MemberRole, Member: o.pub, Role: "member"})
	plain := groupReplica(t, newAccount(t), rules)
	ingest(t, plain, c, append(all, raise, down)...)
	if roleOf(plain, c, x) != "admin" || roleOf(plain, c, o) != "member" || plain.ChainForked(c, f.id) {
		t.Fatalf("x=%q o=%q", roleOf(plain, c, x), roleOf(plain, c, o))
	}
}

// held is the set of events a copy holds, by id.
func held(t *testing.T, l *Log, c Conv) string {
	t.Helper()
	var ids []string
	for _, raw := range l.Export(c, 1<<22) {
		_, id, err := Decode(raw)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id.String())
	}
	sort.Strings(ids)
	return strings.Join(ids, " ")
}

// meet lets a and b open a sync with each other rounds times and carries every answer through.
func meet(a, b *Log, c Conv, rounds int) {
	groups := func(id ConvID) (Conv, bool) { return c, id == c.ID }
	type letter struct {
		from, to *Log
		m        *Sync
	}
	for r := 0; r < rounds; r++ {
		queue := []letter{{a, b, a.Hello([]Conv{c})}, {b, a, b.Hello([]Conv{c})}}
		for n := 0; len(queue) > 0 && n < 1000; n++ {
			x := queue[0]
			queue = queue[1:]
			for _, reply := range x.to.HandleSync(x.from.Self(), x.m, groups) {
				queue = append(queue, letter{x.to, x.from, reply})
			}
		}
	}
}

// What one copy was given and another was not reaches the other by sync, however the numbers hide
// it: the same highest numbers, a second event under a used one, a branch under a later event.
func TestSyncBringsCopiesToOneStateWhateverWasGivenToOne(t *testing.T) {
	for _, shape := range []string{"a second event under a number", "hidden under a later event", "a branch in the middle"} {
		for _, banned := range []bool{false, true} {
			t.Run(shape+map[bool]string{false: "", true: ", the author banned"}[banned], func(t *testing.T) {
				f, a, y, z := newAccount(t), newAccount(t), newAccount(t), newAccount(t)
				rules := testRules{founder: f.id}
				c := Group("g-digest-" + shape)
				lf, la := groupReplica(t, f, rules), groupReplica(t, a, rules)
				r := member(t, lf, c, roster(f, "owner", a, "member", y, "member", z, "member"))
				ingest(t, la, c, r)
				one, _ := say(t, la, c, "one")
				two, _ := say(t, la, c, "two")
				ingest(t, lf, c, one, two)
				common := [][]byte{r, one, two}
				if banned {
					common = append(common, member(t, lf, c, &MemberBody{Action: MemberBan, Member: a.pub}))
				}
				second := forgeOn(t, a, c, KindMsg, 1, 3, nil, &MsgBody{Text: "second"})
				onlyOne := [][]byte{second}
				switch shape {
				case "hidden under a later event":
					later := forgeOn(t, a, c, KindMsg, 3, 4, second, &MsgBody{Text: "later"})
					common = append(common, later)
				case "a branch in the middle":
					// two branches, each with an event after it; one copy lacks the lower event of one
					side := forgeOn(t, a, c, KindMsg, 2, 3, one, &MsgBody{Text: "side"})
					common = append(common, forgeOn(t, a, c, KindMsg, 3, 4, side, &MsgBody{Text: "after side"}),
						forgeOn(t, a, c, KindMsg, 4, 4, two, &MsgBody{Text: "after two"}))
					onlyOne = [][]byte{side}
				}
				ly, lz := groupReplica(t, y, rules), groupReplica(t, z, rules)
				ingestAll(ly, c, append(append([][]byte(nil), common...), onlyOne...))
				ingestAll(lz, c, common)
				ly.RebuildIfNeeded(c)
				lz.RebuildIfNeeded(c)
				meet(ly, lz, c, 5)
				who := []account{f, a, y, z}
				if h1, h2 := held(t, ly, c), held(t, lz, c); h1 != h2 {
					t.Fatalf("the copies hold different events:\n%s\n%s", h1, h2)
				}
				if p1, p2 := picture(t, ly, c, who), picture(t, lz, c, who); p1 != p2 {
					t.Fatalf("the copies differ:\n%s\n--- other:\n%s", p1, p2)
				}
				my, _ := ly.Meta(c)
				mz, _ := lz.Meta(c)
				if !bytes.Equal(my.Digest(), mz.Digest()) {
					t.Fatal("one set of events, two fingerprints")
				}
			})
		}
	}
}

// Cuts are applied by the rank of who made them, not by their place: what a banned admin forges
// against a moderator, placed first, falls before it can take away what the moderator did.
func TestTheHigherRanksCutIsAppliedFirst(t *testing.T) {
	f, a, b, x := newAccount(t), newAccount(t), newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-rank")
	lf, lb := groupReplica(t, f, rules), groupReplica(t, b, rules)
	r := member(t, lf, c, roster(f, "owner", a, "admin", b, "moderator", x, "member"))
	ingest(t, lb, c, r)
	talk, _ := say(t, lf, c, "talk")
	ingest(t, lb, c, talk)
	kickX := member(t, lb, c, &MemberBody{Action: MemberRemove, Member: x.pub})
	ingest(t, lf, c, kickX)
	ban := member(t, lf, c, &MemberBody{Action: MemberBan, Member: a.pub})
	forged := forgeOn(t, a, c, KindMember, 1, lamportOf(t, r)+1, nil, &MemberBody{Action: MemberRemove, Member: b.pub})
	l, got := converge(t, rules, c, newAccount(t), []account{f, a, b, x}, [][]byte{r, talk, kickX, ban, forged})
	if !l.Participant(c, b.id) || l.Participant(c, x.id) {
		t.Fatalf("the forged removal was weighed first:\n%s", got)
	}
}

// The event that closes a gap counts at once when it comes live: nothing asks for a rebuild.
func TestALiveLinkIsWeighedAtOnce(t *testing.T) {
	f, x := newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-live-link")
	lf, lx := groupReplica(t, f, rules), groupReplica(t, x, rules)
	r := member(t, lf, c, roster(f, "owner", x, "member"))
	ingest(t, lx, c, r)
	one, _ := say(t, lx, c, "one")
	two, _ := say(t, lx, c, "two")
	three, _ := say(t, lx, c, "three")
	ingest(t, lf, c, one, two, three)
	ban := member(t, lf, c, &MemberBody{Action: MemberBan, Member: x.pub})
	l := groupReplica(t, newAccount(t), rules)
	ingest(t, l, c, r)
	for _, raw := range [][]byte{ban, one, three, two} {
		_, _, _ = l.Ingest(c, raw)
	}
	if m := texts(t, l, c); !m["one"] || !m["two"] || !m["three"] {
		t.Fatalf("after the link came live: %v", m)
	}
}

// A copy that lacks a link of the founder's chain keeps the start of the history when the founder
// is cut: the group does not lose its beginning.
func TestACutOfTheFounderKeepsTheStart(t *testing.T) {
	f, o := newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-start-kept")
	lf, lo := groupReplica(t, f, rules), groupReplica(t, o, rules)
	r := member(t, lf, c, roster(f, "owner", o, "admin"))
	talk, _ := say(t, lf, c, "founder's words")
	hand := member(t, lf, c, &MemberBody{Action: MemberRole, Member: o.pub, Role: "owner"})
	ingest(t, lo, c, r, talk, hand)
	ban := member(t, lo, c, &MemberBody{Action: MemberBan, Member: f.pub})
	l := groupReplica(t, newAccount(t), rules)
	ingestAll(l, c, [][]byte{r, hand, ban}) // without the message between them
	l.RebuildIfNeeded(c)
	if roleOf(l, c, o) != "owner" || l.Participant(c, f.id) {
		t.Fatalf("o=%q, founder in=%v", roleOf(l, c, o), l.Participant(c, f.id))
	}
}
