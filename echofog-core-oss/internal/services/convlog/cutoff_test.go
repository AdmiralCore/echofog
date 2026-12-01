package convlog

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
)

// forgeAny signs any event of a's, bypassing a's own log (a changed client).
func forgeAny(t *testing.T, a account, c Conv, kind uint32, seq, lamport uint64, body proto.Message) []byte {
	t.Helper()
	e := &Event{Conv: c.ID[:], Author: a.pub, Seq: seq, Lamport: lamport, TsMs: 1, Kind: kind, Body: encodeBody(body)}
	if err := Sign(e, func(m []byte) ([]byte, error) { return signWith(a, m), nil }); err != nil {
		t.Fatal(err)
	}
	raw, err := Encode(e)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// bodyless is the copy anybody who holds an event can make of it: same signature and id, no body.
func bodyless(t *testing.T, raw []byte) []byte {
	t.Helper()
	e, id, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Encode(Strip(e))
	if err != nil {
		t.Fatal(err)
	}
	if _, got, err := Decode(out); err != nil || got != id {
		t.Fatalf("the bodyless copy is not the same event: %v", err)
	}
	return out
}

func lamportOf(t *testing.T, raw []byte) uint64 {
	t.Helper()
	e, _, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	return e.Lamport
}

// picture is what a copy shows: who is in with which rights, the messages, whether the group is
// closed and how far each author's sequence is held.
func picture(t *testing.T, l *Log, c Conv, who []account) string {
	t.Helper()
	var b strings.Builder
	meta, _ := l.Meta(c)
	for i, a := range who {
		fmt.Fprintf(&b, "%d:%+v vv=%d\n", i, l.RightsOf(c, a.id), meta.VV[peerHex(a.id)])
	}
	var msgs []string
	for m := range texts(t, l, c) {
		msgs = append(msgs, m)
	}
	sort.Strings(msgs)
	fmt.Fprintf(&b, "closed=%v msgs=%q", meta.Closed, msgs)
	return b.String()
}

const orders = 24

// converge delivers all in many orders to fresh copies (the roster first in half of them, as an
// invitation does) and requires one picture of all of them, which it returns with one such copy.
func converge(t *testing.T, rules testRules, c Conv, viewer account, who []account, all [][]byte) (*Log, string) {
	t.Helper()
	var first string
	var copy0 *Log
	for round := 0; round < orders; round++ {
		order := append([][]byte(nil), all...)
		rng := rand.New(rand.NewSource(int64(round)))
		from := round % 2
		tail := order[from:]
		rng.Shuffle(len(tail), func(i, j int) { tail[i], tail[j] = tail[j], tail[i] })
		l := groupReplica(t, viewer, rules)
		ingestAll(l, c, order)
		l.RebuildIfNeeded(c)
		got := picture(t, l, c, who)
		if round == 0 {
			first, copy0 = got, l
		} else if got != first {
			t.Fatalf("order %d gives another copy:\n%s\n--- order 0:\n%s", round, got, first)
		}
	}
	return copy0, first
}

// Hole 1: a bodyless copy of a ban, a removal or a demotion that comes first must not take the
// event's place: the full one still applies, and until it comes sync still asks for it.
func TestBodylessCopyOfAMembershipEventDoesNotTakeItsPlace(t *testing.T) {
	for name, tc := range map[string]struct {
		body  func(x account) *MemberBody
		check func(l *Log, c Conv, x account) bool
	}{
		"ban": {func(x account) *MemberBody { return &MemberBody{Action: MemberBan, Member: x.pub} },
			func(l *Log, c Conv, x account) bool { return !l.Participant(c, x.id) }},
		"removal": {func(x account) *MemberBody { return &MemberBody{Action: MemberRemove, Member: x.pub} },
			func(l *Log, c Conv, x account) bool { return !l.Participant(c, x.id) }},
		"demotion": {func(x account) *MemberBody { return &MemberBody{Action: MemberRole, Member: x.pub, Role: "member"} },
			func(l *Log, c Conv, x account) bool { return !l.RightsOf(c, x.id).Roles }},
	} {
		t.Run(name, func(t *testing.T) {
			f, x, y := newAccount(t), newAccount(t), newAccount(t)
			rules := testRules{founder: f.id}
			c := Group("g-hole1")
			lf, ly := groupReplica(t, f, rules), groupReplica(t, y, rules)
			r := member(t, lf, c, roster(f, "owner", x, "admin", y, "member"))
			ingest(t, ly, c, r)
			change := member(t, lf, c, tc.body(x))

			_, fresh, err := ly.Ingest(c, bodyless(t, change))
			if err == nil || fresh {
				t.Fatalf("the bodyless copy was taken: fresh=%v err=%v", fresh, err)
			}
			meta, _ := ly.Meta(c)
			if meta.VV[peerHex(f.id)] != 1 {
				t.Fatalf("the bodyless copy fills the owner's number, sync would not ask again: vv=%d", meta.VV[peerHex(f.id)])
			}
			if _, fresh, err := ly.Ingest(c, change); err != nil || !fresh {
				t.Fatalf("the full event was not taken: fresh=%v err=%v", fresh, err)
			}
			if !tc.check(ly, c, x) {
				t.Fatal("the change has no effect")
			}
		})
	}
}

// A bodyless copy of the close would read as a close that lets nothing through.
func TestBodylessCopyOfTheCloseDoesNotCloseTheGroup(t *testing.T) {
	f, x := newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-hole1-close")
	lf, lx := groupReplica(t, f, rules), groupReplica(t, x, rules)
	r := member(t, lf, c, roster(f, "owner", x, "member"))
	ingest(t, lx, c, r)
	hi, _ := say(t, lx, c, "written before the close")
	ingest(t, lf, c, hi)
	closing, _, err := lf.AppendClose(c)
	if err != nil {
		t.Fatal(err)
	}
	other := groupReplica(t, newAccount(t), rules)
	ingest(t, other, c, r)
	_, _, _ = other.Ingest(c, bodyless(t, closing))
	if meta, _ := other.Meta(c); meta.Closed {
		t.Fatal("a bodyless copy closed the group")
	}
	ingestAll(other, c, [][]byte{hi, closing})
	other.RebuildIfNeeded(c)
	meta, _ := other.Meta(c)
	if !meta.Closed || !texts(t, other, c)["written before the close"] {
		t.Fatalf("after the full close: closed=%v %v", meta.Closed, texts(t, other, c))
	}
}

// keptByAnOlderBuild stores a bodyless copy the way builds before this one did: refused, but
// holding the event's id and its author's number.
func keptByAnOlderBuild(t *testing.T, l *Log, c Conv, raw []byte) {
	t.Helper()
	e, id, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	bc := l.bc(c.ID)
	meta := l.loadMeta(bc, c)
	meta.Clean = 0 // an older build keeps no such field
	tx := l.newTxn(c, bc, meta)
	l.keepRejected(tx, e, id, raw)
	if err := tx.commit(l.marker(e, true), id.String()); err != nil {
		t.Fatal(err)
	}
}

// A copy kept by an older build is forgotten after the update: its number is asked for again and
// the full event applies.
func TestBodylessCopyKeptByAnOlderBuildIsAskedForAgain(t *testing.T) {
	f, x, y := newAccount(t), newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-heal")
	lf := groupReplica(t, f, rules)
	st := memStore(t)
	old := New(st, y.pub, func(m []byte) ([]byte, error) { return signWith(y, m), nil })
	old.SetGroupRules(rules)
	r := member(t, lf, c, roster(f, "owner", x, "admin", y, "member"))
	ingest(t, old, c, r)
	ban := member(t, lf, c, &MemberBody{Action: MemberBan, Member: x.pub})
	after, _ := say(t, lf, c, "the owner writes on")
	keptByAnOlderBuild(t, old, c, bodyless(t, ban))
	ingest(t, old, c, after)

	updated := New(st, y.pub, func(m []byte) ([]byte, error) { return signWith(y, m), nil })
	updated.SetGroupRules(rules)
	have := uint64(0)
	for _, h := range updated.Want(c).GetWant().GetHave() {
		if string(h.Author) == string(f.id[:]) {
			have = h.Seq
		}
	}
	if have != 1 {
		t.Fatalf("after the update the owner's sequence is held up to %d, want 1: the ban is asked for again", have)
	}
	if _, fresh, err := updated.Ingest(c, ban); err != nil || !fresh {
		t.Fatalf("the full ban was not taken: fresh=%v err=%v", fresh, err)
	}
	updated.RebuildIfNeeded(c)
	if updated.Participant(c, x.id) || !texts(t, updated, c)["the owner writes on"] {
		t.Fatalf("after the heal: x in=%v, %v", updated.Participant(c, x.id), texts(t, updated, c))
	}
}

// bannedAdmin is a space whose admin a wrote once and was then banned by the owner.
func bannedAdmin(t *testing.T, conv string) (rules testRules, c Conv, f, a, x, y account, all [][]byte, ban []byte, early uint64) {
	t.Helper()
	f, a, x, y = newAccount(t), newAccount(t), newAccount(t), newAccount(t)
	rules = testRules{founder: f.id}
	c = Group(conv)
	lf, la := groupReplica(t, f, rules), groupReplica(t, a, rules)
	r := member(t, lf, c, roster(f, "owner", a, "admin", x, "member", y, "member"))
	ingest(t, la, c, r)
	hi, _ := say(t, la, c, "a before the ban")
	ingest(t, lf, c, hi)
	ban = member(t, lf, c, &MemberBody{Action: MemberBan, Member: a.pub, UptoSeq: lf.AuthorSeq(c, a.id)})
	return rules, c, f, a, x, y, [][]byte{r, hi, ban}, ban, lamportOf(t, hi)
}

// Hole 2: membership events of a banned admin, new in number and placed before the ban, do
// nothing: no ban, no role, on any copy.
func TestBannedAdminCannotBackdateMembershipEvents(t *testing.T) {
	rules, c, f, a, x, y, all, _, early := bannedAdmin(t, "g-hole2")
	all = append(all,
		forgeAny(t, a, c, KindMember, 2, early, &MemberBody{Action: MemberBan, Member: x.pub}),
		forgeAny(t, a, c, KindMember, 3, early, &MemberBody{Action: MemberRole, Member: y.pub, Role: "admin"}))
	who := []account{f, a, x, y}
	l, got := converge(t, rules, c, newAccount(t), who, all)
	if !l.Participant(c, x.id) || l.RightsOf(c, y.id).Roles || l.Participant(c, a.id) {
		t.Fatalf("the banned admin still acts:\n%s", got)
	}
}

// What a removed moderator forges cannot cut off another member on the way to being refused: the
// cut by the higher rank is weighed first.
func TestARefusedCutCutsNothing(t *testing.T) {
	f, m, x := newAccount(t), newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-hole2-chain")
	lf, lm, lx := groupReplica(t, f, rules), groupReplica(t, m, rules), groupReplica(t, x, rules)
	r := member(t, lf, c, roster(f, "owner", m, "moderator", x, "member"))
	ingest(t, lm, c, r)
	ingest(t, lx, c, r)
	mHi, _ := say(t, lm, c, "m before")
	xOne, _ := say(t, lx, c, "x one")
	ingest(t, lf, c, mHi, xOne)
	ingest(t, lx, c, mHi)
	xTwo, _ := say(t, lx, c, "x two")
	ingest(t, lf, c, xTwo)
	ban := member(t, lf, c, &MemberBody{Action: MemberBan, Member: m.pub, UptoSeq: lf.AuthorSeq(c, m.id)})
	// m, banned, places a removal of x before the ban, saying only x's first message counts
	kick := forgeAny(t, m, c, KindMember, 2, lamportOf(t, mHi), &MemberBody{Action: MemberRemove, Member: x.pub, UptoSeq: 1})
	l, got := converge(t, rules, c, newAccount(t), []account{f, m, x}, [][]byte{r, mHi, xOne, xTwo, ban, kick})
	if !l.Participant(c, x.id) || !texts(t, l, c)["x two"] || !texts(t, l, c)["x one"] {
		t.Fatalf("a refused removal took effect:\n%s", got)
	}
}

// Hole 3: a second event under a number the cut already covers does nothing, whatever its kind.
// Neither of the two counts: which one was written first cannot be told.
func TestASecondEventUnderACountedNumberIsRefusedAfterTheCut(t *testing.T) {
	for name, forge := range map[string]func(t *testing.T, a, x account, c Conv, early uint64) []byte{
		"message": func(t *testing.T, a, _ account, c Conv, early uint64) []byte {
			return forgeAny(t, a, c, KindMsg, 1, early, &MsgBody{Text: "second under 1"})
		},
		"ban": func(t *testing.T, a, x account, c Conv, early uint64) []byte {
			return forgeAny(t, a, c, KindMember, 1, early, &MemberBody{Action: MemberBan, Member: x.pub})
		},
		"channel": func(t *testing.T, a, _ account, c Conv, early uint64) []byte {
			return forgeAny(t, a, c, KindChannel, 1, early, &ChannelBody{Id: "forged", Name: "forged"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			rules, c, f, a, x, y, all, _, early := bannedAdmin(t, "g-hole3-"+name)
			all = append(all, forge(t, a, x, c, early))
			l, got := converge(t, rules, c, newAccount(t), []account{f, a, x, y}, all)
			if !l.Participant(c, x.id) || texts(t, l, c)["second under 1"] {
				t.Fatalf("the second event under a counted number took effect:\n%s", got)
			}
			if chs := l.Channels(c); len(chs) != 0 {
				for _, ch := range chs {
					if ch.ID == "forged" {
						t.Fatal("the forged channel is there")
					}
				}
			}
			if meta, _ := l.Meta(c); meta.Forks[peerHex(a.id)] != 1 {
				t.Fatalf("the two events under one number are not marked: %v", meta.Forks)
			}
		})
	}
}

// A leaving cannot be undone by signing something else under its number.
func TestASecondEventUnderTheLeavingNumberDoesNotBringTheLeaverBack(t *testing.T) {
	f, a, x := newAccount(t), newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-hole3-leave")
	lf, la := groupReplica(t, f, rules), groupReplica(t, a, rules)
	r := member(t, lf, c, roster(f, "owner", a, "admin", x, "member"))
	ingest(t, la, c, r)
	leave := member(t, la, c, &MemberBody{Action: MemberRemove, Member: a.pub})
	forged := forgeAny(t, a, c, KindMember, 1, lamportOf(t, leave), &MemberBody{Action: MemberBan, Member: x.pub})
	l, got := converge(t, rules, c, newAccount(t), []account{f, a, x}, [][]byte{r, leave, forged})
	if l.Participant(c, a.id) || !l.Participant(c, x.id) {
		t.Fatalf("after leaving:\n%s", got)
	}
}

// A member who stays and signs two events under one number (a restored device that starts its
// numbering again does) loses neither: nothing is cut.
func TestTwoEventsUnderOneNumberOfAMemberWhoStaysBothCount(t *testing.T) {
	f, x := newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-restore")
	lf := groupReplica(t, f, rules)
	r := member(t, lf, c, roster(f, "owner", x, "member"))
	one := forgeAny(t, x, c, KindMsg, 1, 2, &MsgBody{Text: "before the restore"})
	again := forgeAny(t, x, c, KindMsg, 1, 3, &MsgBody{Text: "after the restore"})
	l, got := converge(t, rules, c, newAccount(t), []account{f, x}, [][]byte{r, one, again})
	if !texts(t, l, c)["before the restore"] || !texts(t, l, c)["after the restore"] {
		t.Fatalf("a member's messages are gone:\n%s", got)
	}
}

// Whoever left or was removed without a ban comes back by their own join, numbered after the cut.
// Someone who comes back without their old copy numbers from one again: the messages they wrote
// before stay.
func TestARemovedMemberComesBackByTheirOwnJoinAndKeepsTheirMessages(t *testing.T) {
	f, x := newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-rejoin-own")
	lf, lx := groupReplica(t, f, rules), groupReplica(t, x, rules)
	r := member(t, lf, c, roster(f, "owner", x, "member"))
	ingest(t, lx, c, r)
	old, _ := say(t, lx, c, "written before the removal")
	ingest(t, lf, c, old)
	rm := member(t, lf, c, &MemberBody{Action: MemberRemove, Member: x.pub, UptoSeq: lf.AuthorSeq(c, x.id)})
	back := forgeAny(t, x, c, KindMember, 2, 10, &MemberBody{Action: MemberJoin, Member: x.pub})
	again := forgeAny(t, x, c, KindMsg, 1, 11, &MsgBody{Text: "numbered from one again"})
	l, got := converge(t, rules, c, newAccount(t), []account{f, x}, [][]byte{r, old, rm, back, again})
	if !l.Participant(c, x.id) || !texts(t, l, c)["written before the removal"] || !texts(t, l, c)["numbered from one again"] {
		t.Fatalf("after coming back:\n%s", got)
	}
}

// Being let in again does not bring to life what was placed before it under a number used twice and
// decides rights.
func TestARejoinDoesNotReviveAForgedBan(t *testing.T) {
	rules, c, f, a, x, y, all, _, early := bannedAdmin(t, "g-rejoin-forged")
	lf := groupReplica(t, f, rules)
	ingestAll(lf, c, all)
	all = append(all,
		forgeAny(t, a, c, KindMember, 1, early, &MemberBody{Action: MemberBan, Member: x.pub}),
		member(t, lf, c, &MemberBody{Action: MemberUnban, Member: a.pub}),
		member(t, lf, c, &MemberBody{Action: MemberJoin, Member: a.pub, Role: "member"}))
	l, got := converge(t, rules, c, newAccount(t), []account{f, a, x, y}, all)
	if !l.Participant(c, x.id) {
		t.Fatalf("the forged ban counts after the rejoin:\n%s", got)
	}
}
