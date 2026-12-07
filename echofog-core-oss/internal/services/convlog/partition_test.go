package convlog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"testing"
	"time"
)

// A group split in two for a while and joined again: whatever each half did, every copy must show the same
// members, roles, bans, name, channels, pins and messages, in whatever order the events reach it.

type split struct {
	t        *testing.T
	c        Conv
	rules    testRules
	acc      map[string]account
	logs     map[string]*Log
	side     map[string]byte // which half an account is in: 'A' or 'B'
	base     [][]byte
	halves   map[byte][][]byte
	isParted bool
}

// The group before the split: an owner, two admins, a moderator and two members.
var splitNames = []string{"owner", "ann", "bob", "mod", "carl", "dora"}
var splitRoles = map[string]string{"owner": "owner", "ann": "admin", "bob": "admin", "mod": "moderator", "carl": "member", "dora": "member"}

func newSplit(t *testing.T, sideB ...string) *split {
	t.Helper()
	s := &split{t: t, c: Group("g-part"), acc: map[string]account{}, logs: map[string]*Log{}, side: map[string]byte{}, halves: map[byte][][]byte{}}
	for _, n := range splitNames {
		s.acc[n] = newAccount(t)
		s.side[n] = 'A'
	}
	for _, n := range sideB {
		s.side[n] = 'B'
	}
	s.rules = testRules{founder: s.acc["owner"].id}
	for _, n := range splitNames {
		s.logs[n] = groupReplica(t, s.acc[n], s.rules)
	}
	var entries []any
	for _, n := range splitNames {
		entries = append(entries, s.acc[n], splitRoles[n])
	}
	s.do("owner", func(l *Log) ([]byte, EventID, error) {
		return l.AppendKept(s.c, Draft{Kind: KindMember, Body: encodeBody(roster(entries...))})
	})
	s.do("owner", func(l *Log) ([]byte, EventID, error) {
		return l.AppendRole(s.c, &RoleDef{Id: "admin", Perms: PermAll})
	})
	return s
}

// do writes an event on who's log and hands it to those who can hear it: everybody before the split, the
// own half after it.
func (s *split) do(who string, f func(l *Log) ([]byte, EventID, error)) EventID {
	s.t.Helper()
	raw, id, err := f(s.logs[who])
	if err != nil {
		s.t.Fatalf("%s writes: %v", who, err)
	}
	for _, n := range splitNames {
		if n != who && (!s.isParted || s.side[n] == s.side[who]) {
			_, _, _ = s.logs[n].Ingest(s.c, raw)
			s.logs[n].RebuildIfNeeded(s.c)
		}
	}
	if s.isParted {
		s.halves[s.side[who]] = append(s.halves[s.side[who]], raw)
	} else {
		s.base = append(s.base, raw)
	}
	return id
}

// part cuts the network; the half ahead writes a few messages first, so that its clock runs ahead.
func (s *split) part(ahead byte) {
	s.t.Helper()
	s.isParted = true
	for _, n := range splitNames {
		if s.side[n] == ahead {
			for i := 0; i < 6; i++ {
				s.say(n, fmt.Sprintf("filler %d", i))
			}
			return
		}
	}
}

func (s *split) say(who, text string) EventID {
	s.t.Helper()
	return s.do(who, func(l *Log) ([]byte, EventID, error) { return l.AppendMessage(s.c, text, 0, "", EventID{}, EventID{}) })
}

func (s *split) act(who string, b *MemberBody) {
	s.t.Helper()
	s.do(who, func(l *Log) ([]byte, EventID, error) {
		return l.AppendKept(s.c, Draft{Kind: KindMember, Body: encodeBody(b)})
	})
}

func (s *split) remove(who, target string) {
	s.act(who, &MemberBody{Action: MemberRemove, Member: s.acc[target].pub})
}

func (s *split) role(who, target, role string) {
	s.act(who, &MemberBody{Action: MemberRole, Member: s.acc[target].pub, Role: role})
}

// snapshot is all a copy shows of the group.
func (s *split) snapshot(l *Log) string {
	t := s.t
	t.Helper()
	l.RebuildIfNeeded(s.c)
	name := map[string]string{}
	for n, a := range s.acc {
		name[peerHex(a.id)] = n
	}
	var b strings.Builder
	var members []string
	for _, m := range l.Members(s.c) {
		members = append(members, name[peerHex(m.Peer)]+"="+m.Role.Name)
	}
	sort.Strings(members)
	var banned []string
	for _, m := range l.Banned(s.c) {
		banned = append(banned, name[peerHex(m.Peer)])
	}
	sort.Strings(banned)
	fmt.Fprintf(&b, "members=%v\nbanned=%v\n", members, banned)
	meta, _ := l.GroupMeta(s.c)
	fmt.Fprintf(&b, "name=%q about=%q\n", meta.Name, meta.Description)
	roles, _ := json.Marshal(l.Roles(s.c))
	chans, _ := json.Marshal(l.Channels(s.c))
	fmt.Fprintf(&b, "roles=%s\nchannels=%s\n", roles, chans)
	pins, _ := l.Pins(s.c)
	var pinned []string
	for _, m := range pins {
		pinned = append(pinned, m.Text)
	}
	sort.Strings(pinned)
	var msgs []string
	for m := range texts(t, l, s.c) {
		if !strings.HasPrefix(m, "filler") {
			msgs = append(msgs, m)
		}
	}
	sort.Strings(msgs)
	fmt.Fprintf(&b, "pins=%q\nmsgs=%q\nclosed=%v\ndigest=%x", pinned, msgs, l.Closed(s.c), l.Digest(s.c))
	return b.String()
}

// join joins the halves again and requires one picture: of fresh copies that get everything in many orders,
// and of the copies of both halves, which get the other half's events after their own, forwards or backwards.
// It returns the picture without the digest.
func (s *split) join() string {
	t := s.t
	t.Helper()
	all := append(append(append([][]byte(nil), s.base...), s.halves['A']...), s.halves['B']...)
	var want string
	check := func(what string, l *Log) {
		t.Helper()
		got := s.snapshot(l)
		if want == "" {
			want = got
		} else if got != want {
			t.Fatalf("%s shows another group:\n%s\n--- the first copy:\n%s", what, got, want)
		}
	}
	for round := 0; round < orders; round++ {
		order := append([][]byte(nil), all...)
		rng := rand.New(rand.NewSource(int64(round)))
		tail := order[round%2:]
		rng.Shuffle(len(tail), func(i, j int) { tail[i], tail[j] = tail[j], tail[i] })
		l := groupReplica(t, s.acc["dora"], s.rules)
		ingestAll(l, s.c, order)
		check(fmt.Sprintf("a fresh copy, order %d", round), l)
	}
	for i, n := range splitNames {
		if !strings.Contains(line(want, "members="), n+"=") {
			continue // who was put out gets nothing more
		}
		other := s.halves['A']
		if s.side[n] == 'A' {
			other = s.halves['B']
		}
		late := append([][]byte(nil), other...)
		if i%2 == 1 {
			for a, b := 0, len(late)-1; a < b; a, b = a+1, b-1 {
				late[a], late[b] = late[b], late[a]
			}
		}
		for _, raw := range late {
			_, _, _ = s.logs[n].Ingest(s.c, raw)
			s.logs[n].RebuildIfNeeded(s.c)
		}
		// what came before what it hangs on is asked for again, as a sync would
		ingestAll(s.logs[n], s.c, late)
		check(n+"'s own copy", s.logs[n])
	}
	want, _, _ = strings.Cut(want, "\ndigest=")
	return want
}

// both runs a scenario with the clock of either half ahead.
func both(t *testing.T, sideB []string, play func(s *split), verify func(t *testing.T, ahead byte, got string)) {
	for _, ahead := range []byte{'A', 'B'} {
		t.Run("ahead="+string(ahead), func(t *testing.T) {
			s := newSplit(t, sideB...)
			s.part(ahead)
			play(s)
			got := s.join()
			t.Logf("\n%s", got)
			verify(t, ahead, got)
		})
	}
}

func line(got, prefix string) string {
	for _, l := range strings.Split(got, "\n") {
		if strings.HasPrefix(l, prefix) {
			return l
		}
	}
	return ""
}

func wantIn(t *testing.T, got, prefix string, in bool, what ...string) {
	t.Helper()
	l := line(got, prefix)
	for _, w := range what {
		if strings.Contains(l, w) != in {
			t.Errorf("%q in %s: want %v, got %s", w, prefix, in, l)
		}
	}
}

// 1. Two admins in different halves remove each other: neither outranks the other, so neither goes.
func TestPartitionAdminsRemoveEachOther(t *testing.T) {
	both(t, []string{"bob", "dora"}, func(s *split) {
		s.remove("ann", "bob")
		s.remove("bob", "ann")
		s.say("ann", "ann after")
		s.say("bob", "bob after")
	}, func(t *testing.T, _ byte, got string) {
		wantIn(t, got, "members=", true, "ann=admin", "bob=admin")
		wantIn(t, got, "msgs=", true, "ann after", "bob after")
	})
}

// 1b. The owner removes an admin in one half while that admin removes, grants and renames in the other:
// nothing of what the removed one did unseen counts, and none of it comes back.
func TestPartitionRemovedAdminActsOnInTheOtherHalf(t *testing.T) {
	both(t, []string{"bob", "carl", "dora"}, func(s *split) {
		s.remove("owner", "bob")
		s.say("carl", "carl stays")
		s.remove("bob", "carl")
		s.role("bob", "dora", "moderator")
		s.do("bob", func(l *Log) ([]byte, EventID, error) { return l.AppendGroupMeta(s.c, "bob's name", "") })
		s.do("bob", func(l *Log) ([]byte, EventID, error) {
			return l.AppendChannel(s.c, ChannelSpec{ID: "bobs", Name: "bobs"})
		})
		msg := s.say("bob", "bob unseen")
		s.do("bob", func(l *Log) ([]byte, EventID, error) { return l.AppendPin(s.c, msg, true) })
	}, func(t *testing.T, _ byte, got string) {
		wantIn(t, got, "members=", false, "bob=")
		wantIn(t, got, "members=", true, "carl=member", "dora=member")
		wantIn(t, got, "name=", false, "bob's name")
		wantIn(t, got, "channels=", false, "bobs")
		wantIn(t, got, "msgs=", false, "bob unseen")
		wantIn(t, got, "msgs=", true, "carl stays")
		wantIn(t, got, "pins=", false, "bob unseen")
	})
}

// 2. An admin is made a moderator in one half while they remove a member in the other.
func TestPartitionDemotedWhileRemovingAThirdOne(t *testing.T) {
	both(t, []string{"bob", "carl"}, func(s *split) {
		s.role("owner", "bob", "member")
		s.say("carl", "carl stays")
		s.remove("bob", "carl")
	}, func(t *testing.T, _ byte, got string) {
		wantIn(t, got, "members=", true, "bob=member", "carl=member")
		wantIn(t, got, "msgs=", true, "carl stays")
	})
}

// 2b. The same, but the demoted one keeps the right to remove (admin to moderator): the order of the log
// decides, the same for everybody.
func TestPartitionDemotedButStillMayRemove(t *testing.T) {
	both(t, []string{"bob", "carl"}, func(s *split) {
		s.role("owner", "bob", "moderator")
		s.remove("bob", "carl")
	}, func(t *testing.T, _ byte, got string) {
		wantIn(t, got, "members=", true, "bob=moderator")
	})
}

// 3. A member removed in one half goes on writing in the other: what the remover had not seen does not count.
func TestPartitionRemovedMemberKeepsWriting(t *testing.T) {
	both(t, []string{"carl", "dora"}, func(s *split) {
		s.remove("ann", "carl")
		msg := s.say("carl", "carl unseen")
		s.do("carl", func(l *Log) ([]byte, EventID, error) { return l.AppendReact(s.c, msg, "👍", true) })
		s.say("dora", "dora answers")
	}, func(t *testing.T, _ byte, got string) {
		wantIn(t, got, "members=", false, "carl=")
		wantIn(t, got, "msgs=", false, "carl unseen")
		wantIn(t, got, "msgs=", true, "dora answers")
	})
}

// 4. Both halves rename the group and redefine a role and a channel.
func TestPartitionBothHalvesChangeNameAndRules(t *testing.T) {
	both(t, []string{"bob", "dora"}, func(s *split) {
		for _, x := range []struct{ who, tag string }{{"ann", "A"}, {"bob", "B"}} {
			s.do(x.who, func(l *Log) ([]byte, EventID, error) { return l.AppendGroupMeta(s.c, "name "+x.tag, "about "+x.tag) })
			s.do(x.who, func(l *Log) ([]byte, EventID, error) {
				return l.AppendRole(s.c, &RoleDef{Id: "guest", Title: "guest " + x.tag, Rank: 5, Perms: PermSend})
			})
			s.do(x.who, func(l *Log) ([]byte, EventID, error) {
				return l.AppendChannel(s.c, ChannelSpec{ID: "news", Name: "news " + x.tag})
			})
		}
	}, func(t *testing.T, _ byte, got string) {
		// one of the two wins whole, never a mix of name and description
		l := line(got, "name=")
		if l != `name="name A" about="about A"` && l != `name="name B" about="about B"` {
			t.Errorf("mixed: %s", l)
		}
	})
}

// 5. The owner gives a role in one half; in the other half an admin takes it back.
func TestPartitionRoleGivenAndTakenBack(t *testing.T) {
	both(t, []string{"bob", "carl"}, func(s *split) {
		s.role("owner", "carl", "moderator")
		s.say("carl", "carl writes")
		s.role("bob", "carl", "subscriber")
	}, func(t *testing.T, _ byte, got string) {
		l := line(got, "members=")
		if !strings.Contains(l, "carl=moderator") && !strings.Contains(l, "carl=subscriber") {
			t.Errorf("carl has neither role: %s", l)
		}
	})
}

// 5b. A ban in one half, an invitation back by role in the other: the ban stands.
func TestPartitionBanAndRoleChange(t *testing.T) {
	both(t, []string{"bob", "carl"}, func(s *split) {
		s.act("owner", &MemberBody{Action: MemberBan, Member: s.acc["carl"].pub})
		s.role("bob", "carl", "moderator")
		s.say("carl", "carl unseen")
	}, func(t *testing.T, _ byte, got string) {
		wantIn(t, got, "members=", false, "carl=")
		wantIn(t, got, "banned=", true, "carl")
		wantIn(t, got, "msgs=", false, "carl unseen")
	})
}

// 6. An admin the owner removes in one half deletes another's message and removes a channel in the other:
// neither counts, and the message is there for every copy, also for one that got the deletion first.
func TestPartitionRemovedAdminDeletes(t *testing.T) {
	for _, ahead := range []byte{'A', 'B'} {
		t.Run("ahead="+string(ahead), func(t *testing.T) {
			s := newSplit(t, "bob", "dora")
			msg := s.say("dora", "dora's words")
			s.do("owner", func(l *Log) ([]byte, EventID, error) {
				return l.AppendChannel(s.c, ChannelSpec{ID: "news", Name: "news"})
			})
			s.part(ahead)
			s.remove("owner", "bob")
			s.do("bob", func(l *Log) ([]byte, EventID, error) { return l.AppendDelete(s.c, msg) })
			s.do("bob", func(l *Log) ([]byte, EventID, error) {
				return l.AppendChannel(s.c, ChannelSpec{ID: "news", Name: "news", Remove: true})
			})
			got := s.join()
			t.Logf("\n%s", got)
			wantIn(t, got, "msgs=", true, "dora's words")
			wantIn(t, got, "channels=", true, "news")
		})
	}
}

// 7. A member timed out in one half goes on writing in the other, and an admin who leaves is promoted
// there at the same time.
func TestPartitionTimeoutAndLeaving(t *testing.T) {
	both(t, []string{"carl", "bob"}, func(s *split) {
		s.do("ann", func(l *Log) ([]byte, EventID, error) { return l.AppendTimeout(s.c, s.acc["carl"].pub, 1<<40, 0) })
		s.say("carl", "carl unseen")
		s.remove("bob", "bob")
		s.role("owner", "bob", "moderator")
	}, func(t *testing.T, _ byte, got string) {
		wantIn(t, got, "members=", false, "bob=")
	})
}

// textHeld reports whether the copy still keeps the body of the message id.
func textHeld(t *testing.T, l *Log, c Conv, id EventID) bool {
	t.Helper()
	entries, err := l.st.FindValues(bs(pfxEvent+l.bc(c.ID)+"/"), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, en := range entries {
		e, got, err := Decode(en.Value)
		if err == nil && got == id {
			return !Stripped(e)
		}
	}
	t.Fatal("the event is not held")
	return false
}

// What a moderator deletes is hidden at once and erased seven days after the copy took the deletion; what the
// author deletes is erased at once.
func TestAModeratorsDeletionErasesAfterSevenDays(t *testing.T) {
	s := newSplit(t)
	theirs := s.say("dora", "dora's words")
	edited := s.do("dora", func(l *Log) ([]byte, EventID, error) { return l.AppendEdit(s.c, theirs, "dora's new words") })
	own := s.say("carl", "carl's words")
	l := s.logs["mod"]
	now := time.Now()
	l.SetClock(func() time.Time { return now })
	s.do("mod", func(l *Log) ([]byte, EventID, error) { return l.AppendDelete(s.c, theirs) })
	s.do("carl", func(l *Log) ([]byte, EventID, error) { return l.AppendDelete(s.c, own) })

	hidden := func(when string) {
		t.Helper()
		for text := range texts(t, l, s.c) {
			if strings.Contains(text, "words") {
				t.Fatalf("%s: %q is shown", when, text)
			}
		}
	}
	hidden("at once")
	if textHeld(t, l, s.c, own) {
		t.Fatal("the author's own deletion did not erase at once")
	}
	if !textHeld(t, l, s.c, theirs) || !textHeld(t, l, s.c, edited) {
		t.Fatal("a moderator's deletion erased at once")
	}
	now = now.Add(7*24*time.Hour - time.Minute)
	hidden("before the term")
	l.RebuildIfNeeded(s.c)
	if !textHeld(t, l, s.c, theirs) {
		t.Fatal("erased before seven days")
	}
	now = now.Add(2 * time.Minute)
	// the app started again: the term is on disk, and the first read finds it past
	mod := s.acc["mod"]
	l = New(l.st, mod.pub, func(b []byte) ([]byte, error) { return signWith(mod, b), nil })
	l.SetGroupRules(s.rules)
	l.SetClock(func() time.Time { return now })
	hidden("after the term")
	if textHeld(t, l, s.c, theirs) || textHeld(t, l, s.c, edited) {
		t.Fatal("not erased after seven days")
	}
}

// handedOn reports whether l gives the body of the message id to others: to a snapshot (history for a newcomer)
// and to a copy that asks by sync.
func handedOn(t *testing.T, s *split, l *Log, id EventID) (export, sync bool) {
	t.Helper()
	full := func(raws [][]byte) bool {
		found := false
		for _, raw := range raws {
			if e, got, err := Decode(raw); err == nil && got == id {
				found = true
				if !Stripped(e) {
					return true
				}
			}
		}
		if !found {
			t.Fatal("the event is not handed on at all")
		}
		return false
	}
	newcomer := groupReplica(t, s.acc["ann"], s.rules)
	var answered [][]byte
	groups := func(ConvID) (Conv, bool) { return s.c, true }
	for _, m := range l.HandleSync(s.acc["ann"].id, newcomer.Want(s.c), groups) {
		answered = append(answered, m.GetEvents().GetEvents()...)
	}
	return full(l.Export(s.c, 1<<20)), full(answered)
}

// The term runs from the date of the deletion, not from when a copy got it; and while a body waits for it, it is
// given to nobody.
func TestAHeldBodyIsNotHandedOnAndItsTermRunsFromTheDeletion(t *testing.T) {
	s := newSplit(t)
	msg := s.say("dora", "dora's words")
	edit := s.do("dora", func(l *Log) ([]byte, EventID, error) { return l.AppendEdit(s.c, msg, "dora's new words") })
	start := time.Now()
	mod := s.logs["mod"]
	mod.SetClock(func() time.Time { return start })
	// carl's copy hears of the deletion six days later
	late := s.logs["carl"]
	now := start.Add(6 * 24 * time.Hour)
	late.SetClock(func() time.Time { return now })
	s.do("mod", func(l *Log) ([]byte, EventID, error) { return l.AppendDelete(s.c, msg) })

	for _, id := range []EventID{msg, edit} {
		if !textHeld(t, late, s.c, id) {
			t.Fatal("the copy that had the body lost it before the term")
		}
		if export, sync := handedOn(t, s, late, id); export || sync {
			t.Fatalf("a hidden body is handed on: export %v, sync %v", export, sync)
		}
	}
	// a newcomer gets the history and never the body
	newcomer := groupReplica(t, s.acc["ann"], s.rules)
	newcomer.ImportHistory(s.c, late.Export(s.c, 1<<20))
	if textHeld(t, newcomer, s.c, msg) || textHeld(t, newcomer, s.c, edit) {
		t.Fatal("a newcomer holds the hidden body")
	}
	now = start.Add(8 * 24 * time.Hour)
	_, _, _ = late.History(s.c, "", 10)
	if textHeld(t, late, s.c, msg) || textHeld(t, late, s.c, edit) {
		t.Fatal("a copy that got the deletion on day six still holds the text on day eight")
	}
}

// A deletion that turns out to be without the right: the body is handed on again.
func TestABodyIsHandedOnAgainWhenTheDeletionFalls(t *testing.T) {
	s := newSplit(t, "bob", "dora")
	msg := s.say("dora", "dora's words")
	s.part('A')
	s.remove("owner", "bob")
	s.do("bob", func(l *Log) ([]byte, EventID, error) { return l.AppendDelete(s.c, msg) })
	if export, sync := handedOn(t, s, s.logs["dora"], msg); export || sync {
		t.Fatalf("hidden, yet handed on: export %v, sync %v", export, sync)
	}
	s.join()
	if export, sync := handedOn(t, s, s.logs["dora"], msg); !export || !sync {
		t.Fatalf("shown again, yet not handed on: export %v, sync %v", export, sync)
	}
}

// A deletion that reaches a copy late (a split longer than the term, or a date set back) still leaves the body one
// more day: the removal of whoever deleted may be on its way with it.
func TestALateDeletionLeavesADayToFall(t *testing.T) {
	s := newSplit(t, "bob", "dora")
	msg := s.say("dora", "dora's words")
	now := time.Now().Add(9 * 24 * time.Hour)
	s.logs["dora"].SetClock(func() time.Time { return now })
	s.part('A')
	s.remove("owner", "bob")
	s.do("bob", func(l *Log) ([]byte, EventID, error) { return l.AppendDelete(s.c, msg) })
	if !textHeld(t, s.logs["dora"], s.c, msg) {
		t.Fatal("a deletion nine days old erased as it came")
	}
	now = now.Add(23 * time.Hour)
	s.join()
	if _, shown := texts(t, s.logs["dora"], s.c)["dora's words"]; !shown {
		t.Fatal("the deletion fell and the message did not come back")
	}
}

func TestALateDeletionErasesAfterADay(t *testing.T) {
	s := newSplit(t)
	msg := s.say("dora", "dora's words")
	now := time.Now().Add(9 * 24 * time.Hour)
	l := s.logs["carl"]
	l.SetClock(func() time.Time { return now })
	s.do("mod", func(l *Log) ([]byte, EventID, error) { return l.AppendDelete(s.c, msg) })
	now = now.Add(24*time.Hour - time.Minute)
	_, _, _ = l.History(s.c, "", 10)
	if !textHeld(t, l, s.c, msg) {
		t.Fatal("erased within the day")
	}
	now = now.Add(2 * time.Minute)
	_, _, _ = l.History(s.c, "", 10)
	if textHeld(t, l, s.c, msg) {
		t.Fatal("not erased after the day")
	}
}

// A message a second device of the author wrote stands in its own lane: its body is erased there all the same.
func TestABodyInALaneIsErased(t *testing.T) {
	s := newSplit(t)
	s.logs["dora"].SetLane(func() []byte { return bytes.Repeat([]byte{1}, laneLen) })
	own := s.say("dora", "dora's own words")
	theirs := s.say("dora", "dora's other words")
	s.do("dora", func(l *Log) ([]byte, EventID, error) { return l.AppendDelete(s.c, own) })
	s.do("mod", func(l *Log) ([]byte, EventID, error) { return l.AppendDelete(s.c, theirs) })
	l := s.logs["carl"]
	if textHeld(t, l, s.c, own) {
		t.Fatal("the author's deletion left the body")
	}
	if !textHeld(t, l, s.c, theirs) {
		t.Fatal("a moderator's deletion erased at once")
	}
	l.SetClock(func() time.Time { return time.Now().Add(8 * 24 * time.Hour) })
	_, _, _ = l.History(s.c, "", 10)
	if textHeld(t, l, s.c, theirs) {
		t.Fatal("not erased after the term")
	}
}
