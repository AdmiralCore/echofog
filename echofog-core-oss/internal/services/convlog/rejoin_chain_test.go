package convlog

import (
	"bytes"
	"fmt"
	"testing"
)

// A member was removed with several events behind them and took the group off their list: the copy is
// new. The join and the first messages are written before the old history of their own comes back
// from the others, and more after it. Whoever sees the group sees every one of them: the older events
// of their own that arrive late do not take the head of the new chain away.
func TestOwnHistoryComingBackDoesNotCutTheNewChainOff(t *testing.T) {
	for _, back := range []string{"after one message", "at once", "before the join"} {
		t.Run(back, func(t *testing.T) {
			f, x := newAccount(t), newAccount(t)
			rules := testRules{founder: f.id}
			c := Group("g-own-history-" + back)
			lf, lx := groupReplica(t, f, rules), groupReplica(t, x, rules)
			r := member(t, lf, c, roster(f, "owner", x, "member"))
			ingest(t, lx, c, r)
			var old [][]byte
			for _, text := range []string{"old one", "old two", "old three"} {
				raw, _ := say(t, lx, c, text)
				old = append(old, raw)
			}
			ingest(t, lf, c, old...)
			rm := member(t, lf, c, &MemberBody{Action: MemberRemove, Member: x.pub})

			// the copy is new: it has the group's history without x's own events yet
			again := groupReplica(t, x, rules)
			ingest(t, again, c, r, rm)
			all := [][]byte{r, rm}
			all = append(all, old...)
			late := func() {
				for _, raw := range old {
					_, _, _ = again.Ingest(c, raw) // kept, even where the removal still says no
				}
			}
			if back == "before the join" {
				late()
			}
			join := member(t, again, c, &MemberBody{Action: MemberJoin, Member: x.pub})
			all = append(all, join)
			var news [][]byte
			write := func(text string) {
				raw, _ := say(t, again, c, text)
				news = append(news, raw)
			}
			switch back {
			case "after one message":
				write("new one")
				late()
			case "at once":
				late()
				write("new one")
			default:
				write("new one")
			}
			write("new two")
			write("new three")
			all = append(all, news...)
			// every new event names the one before it, from the join on
			prev := fullHash(t, join)
			for i, raw := range news {
				if got := decoded(t, raw).Prev; !bytes.Equal(got, prev) {
					t.Fatalf("new event %d names %x, want the one before it %x", i, got, prev)
				}
				prev = fullHash(t, raw)
			}
			l, got := converge(t, rules, c, newAccount(t), []account{f, x}, all)
			m := texts(t, l, c)
			for _, text := range []string{"old one", "old two", "old three", "new one", "new two", "new three"} {
				if !m[text] {
					t.Fatalf("%q is not shown:\n%s", text, got)
				}
			}
			if !l.Participant(c, x.id) {
				t.Fatalf("x is out:\n%s", got)
			}
		})
	}
}

// What a removed member signs after they were let in again counts only if its chain reaches that
// admission: not an event that continues the old chain, a branch from an older event, or one that
// names nothing, however late its clock and number.
func TestAfterReadmissionOnlyAChainThroughTheAdmissionCounts(t *testing.T) {
	f, x := newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-readmit-chain")
	lf, lx := groupReplica(t, f, rules), groupReplica(t, x, rules)
	r := member(t, lf, c, roster(f, "owner", x, "member"))
	ingest(t, lx, c, r)
	one, _ := say(t, lx, c, "old one")
	two, _ := say(t, lx, c, "old two")
	ingest(t, lf, c, one, two)
	rm := member(t, lf, c, &MemberBody{Action: MemberRemove, Member: x.pub})
	join := member(t, lf, c, &MemberBody{Action: MemberJoin, Member: x.pub, Role: "member"})
	ingest(t, lx, c, rm, join)
	good, _ := say(t, lx, c, "through the admission")
	if got := decoded(t, good).Prev; !bytes.Equal(got, fullHash(t, join)) {
		t.Fatalf("the first event after the admission names %x", got)
	}
	after := lamportOf(t, join) + 5
	all := [][]byte{r, one, two, rm, join, good}
	for name, forged := range map[string][]byte{
		"continues the old chain":  forgeOn(t, x, c, KindMsg, 20, after, two, &MsgBody{Text: "forged: continues the old chain"}),
		"branches from an old one": forgeOn(t, x, c, KindMsg, 21, after, one, &MsgBody{Text: "forged: branches from an old one"}),
		"names nothing":            forgeOn(t, x, c, KindMsg, 22, after, nil, &MsgBody{Text: "forged: names nothing"}),
	} {
		_ = name
		all = append(all, forged)
	}
	l, got := converge(t, rules, c, newAccount(t), []account{f, x}, all)
	m := texts(t, l, c)
	for _, text := range []string{"old one", "old two", "through the admission"} {
		if !m[text] {
			t.Fatalf("%q is not shown:\n%s", text, got)
		}
	}
	for text := range m {
		if len(text) > 7 && text[:7] == "forged:" {
			t.Fatalf("%q counts:\n%s", text, got)
		}
	}
	_ = fmt.Sprint
}

// A copy that has written goes on with its own chain. Older events of the same account that come from
// elsewhere do not take the head, except one that continues it: that is the account's own next event
// (written on another device) and the copy goes on from it.
func TestAnOwnEventThatContinuesTheHeadIsTaken(t *testing.T) {
	f, x := newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-own-continues")
	lf, lx := groupReplica(t, f, rules), groupReplica(t, x, rules)
	r := member(t, lf, c, roster(f, "owner", x, "member"))
	ingest(t, lx, c, r)
	one, _ := say(t, lx, c, "one")
	// the same account on another device wrote the next event, and a higher number
	two := forgeOn(t, x, c, KindMsg, 5, lamportOf(t, one)+1, one, &MsgBody{Text: "two, from the other device"})
	ingest(t, lx, c, two)
	three, _ := say(t, lx, c, "three")
	if got := decoded(t, three).Prev; !bytes.Equal(got, fullHash(t, two)) {
		t.Fatalf("the next event names %x, want the one that continued the head %x", got, fullHash(t, two))
	}
}

// What a copy knows of its own chain survives a rebuild from the stored events: after it, older events
// of the same account that come from elsewhere still do not take the head.
func TestOwnLocalSurvivesARebuild(t *testing.T) {
	f, x := newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-own-local-rebuild")
	lf, lx := groupReplica(t, f, rules), groupReplica(t, x, rules)
	r := member(t, lf, c, roster(f, "owner", x, "member"))
	ingest(t, lx, c, r)
	one, _ := say(t, lx, c, "one")
	if _, err := lx.rebuildForTest(c); err != nil {
		t.Fatal(err)
	}
	old := forgeOn(t, x, c, KindMsg, 9, 2, nil, &MsgBody{Text: "an old event of the same account"})
	_, _, _ = lx.Ingest(c, old)
	two, _ := say(t, lx, c, "two")
	if got := decoded(t, two).Prev; !bytes.Equal(got, fullHash(t, one)) {
		t.Fatalf("after the rebuild the next event names %x, want the last one written here %x", got, fullHash(t, one))
	}
}
