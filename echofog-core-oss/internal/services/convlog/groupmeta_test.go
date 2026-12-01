package convlog

import (
	"errors"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

// metaGroup is a group of an owner and some members, each with a replica of its own.
type metaGroup struct {
	t       *testing.T
	c       Conv
	rules   testRules
	who     []account
	logs    []*Log
	history [][]byte
}

// newMetaGroup makes a group whose first account is the owner; the others have the roles given.
func newMetaGroup(t *testing.T, roles ...string) *metaGroup {
	t.Helper()
	g := &metaGroup{t: t, c: Group("meta")}
	owner := newAccount(t)
	g.rules = testRules{founder: owner.id}
	g.who = []account{owner}
	entries := []any{owner, "owner"}
	for _, r := range roles {
		a := newAccount(t)
		g.who = append(g.who, a)
		entries = append(entries, a, r)
	}
	for _, a := range g.who {
		l := groupReplica(t, a, g.rules)
		if err := l.Open(g.c); err != nil {
			t.Fatal(err)
		}
		g.logs = append(g.logs, l)
	}
	g.spread(member(t, g.logs[0], g.c, roster(entries...)))
	return g
}

// spread gives an event to every replica.
func (g *metaGroup) spread(raw []byte) {
	g.history = append(g.history, raw)
	for _, l := range g.logs {
		ingestAll(l, g.c, [][]byte{raw})
	}
}

// rename writes a record as replica i, and gives it to the others.
func (g *metaGroup) rename(i int, name, desc string) []byte {
	g.t.Helper()
	raw, _, err := g.logs[i].AppendGroupMeta(g.c, name, desc)
	if err != nil {
		g.t.Fatalf("replica %d renames: %v", i, err)
	}
	g.spread(raw)
	return raw
}

// forge writes a record as replica i whatever its rights: what a changed build would send.
func (g *metaGroup) forge(i int, name, desc string) []byte {
	g.t.Helper()
	body, err := proto.Marshal(&GroupMetaBody{Name: name, Description: desc})
	if err != nil {
		g.t.Fatal(err)
	}
	raw, _, err := g.logs[i].AppendKept(g.c, Draft{Kind: KindGroupMeta, Body: body})
	if err != nil || raw == nil {
		g.t.Fatalf("the stand cannot write the record of replica %d: %v", i, err)
	}
	g.spread(raw)
	return raw
}

// want checks the name and the description at every replica; name "" means that there is no record.
func (g *metaGroup) want(name, desc, when string) {
	g.t.Helper()
	for i, l := range g.logs {
		m, ok := l.GroupMeta(g.c)
		switch {
		case name == "" && ok:
			g.t.Errorf("%s: replica %d has a record %q, want none", when, i, m.Name)
		case name != "" && (!ok || m.Name != name || m.Description != desc):
			g.t.Errorf("%s: replica %d has %v %q / %q, want %q / %q", when, i, ok, m.Name, m.Description, name, desc)
		}
	}
}

func TestGroupMetaOfTheOwnerReachesEveryReplica(t *testing.T) {
	g := newMetaGroup(t, "member", "member")
	g.want("", "", "a new group")
	g.rename(0, "Новое имя", "новое описание\nв две строки")
	g.want("Новое имя", "новое описание\nв две строки", "after the owner renamed")
	g.rename(0, "Ещё имя", "")
	g.want("Ещё имя", "", "the record is the whole value")
}

func TestGroupMetaTakesTheRightToManageTheGroup(t *testing.T) {
	// the built-in admin manages channels and roles, not the group itself
	g := newMetaGroup(t, "admin", "member")
	for i := 1; i <= 2; i++ {
		if _, _, err := g.logs[i].AppendGroupMeta(g.c, "чужое", ""); !errors.Is(err, ErrForbidden) {
			t.Errorf("replica %d without the right: %v, want ErrForbidden", i, err)
		}
	}
	// a changed build writes the record anyway: nobody gives it effect
	g.forge(1, "подмена администратора", "x")
	g.forge(2, "подмена участника", "y")
	g.want("", "", "records of members without the right")
	g.rename(0, "по праву", "")
	g.forge(2, "подмена после", "z")
	g.want("по праву", "", "a later record without the right")
}

func TestGroupMetaOfARoleWithTheRight(t *testing.T) {
	g := newMetaGroup(t, "member")
	def, _, err := g.logs[0].AppendRole(g.c, &RoleDef{Id: "editor", Rank: 20, Perms: PermSend | PermManageGroup})
	if err != nil {
		t.Fatal(err)
	}
	g.spread(def)
	g.spread(member(t, g.logs[0], g.c, &MemberBody{Action: MemberRole, Member: g.who[1].pub, Role: "editor"}))
	if !g.logs[1].RightsOf(g.c, g.who[1].id).Info {
		t.Fatal("a role with PermManageGroup does not give the right")
	}
	g.rename(1, "от редактора", "")
	g.want("от редактора", "", "a record of a role with the right")
	// the right is taken away: what was written with it stays, nothing new counts
	g.spread(member(t, g.logs[0], g.c, &MemberBody{Action: MemberRole, Member: g.who[1].pub, Role: "member"}))
	g.want("от редактора", "", "after the demotion")
	g.forge(1, "после разжалования", "")
	g.want("от редактора", "", "a record written after the demotion")
}

func TestGroupMetaLastInTheOrderOfTheLogWins(t *testing.T) {
	g := newMetaGroup(t, "member")
	first, _, err := g.logs[0].AppendGroupMeta(g.c, "первое", "")
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := g.logs[0].AppendGroupMeta(g.c, "второе", "")
	if err != nil {
		t.Fatal(err)
	}
	// the other replica gets them the other way round
	ingestAll(g.logs[1], g.c, [][]byte{second, first})
	g.want("второе", "", "delivered in reverse order")
}

func TestGroupMetaLimits(t *testing.T) {
	long := strings.Repeat("я", MaxGroupName)
	bad := []struct{ name, desc, why string }{
		{"", "", "an empty name"},
		{"   ", "", "a name of spaces"},
		{" имя", "", "a leading space"},
		{"имя ", "", "a trailing space"},
		{long + "я", "", "a long name"},
		{"две\nстроки", "", "a line feed in the name"},
		{"колокол\a", "", "a control character"},
		{"abc\u202egpj.exe", "", "a bidirectional override in the name"},
		{"имя", "\u2067текст", "a bidirectional isolate in the description"},
		{"имя", "таб\t", "a control character in the description"},
		{"имя", strings.Repeat("я", MaxGroupDesc+1), "a long description"},
		{string([]byte{0xff, 0xfe}), "", "a name that is not UTF-8"},
	}
	g := newMetaGroup(t)
	for _, b := range bad {
		if ValidGroupMeta(b.name, b.desc) {
			t.Errorf("%s: valid", b.why)
		}
		if _, _, err := g.logs[0].AppendGroupMeta(g.c, b.name, b.desc); !errors.Is(err, ErrBadBody) {
			t.Errorf("%s: the sender gets %v, want ErrBadBody", b.why, err)
		}
	}
	for _, ok := range [][2]string{{long, strings.Repeat("я", MaxGroupDesc)}, {"a", "строка\nи ещё"}} {
		if !ValidGroupMeta(ok[0], ok[1]) {
			t.Errorf("%d and %d characters: not valid", len([]rune(ok[0])), len([]rune(ok[1])))
		}
	}
}

// The receiver judges the limits again: a record that breaks one has no effect, whoever wrote it.
func TestGroupMetaLimitsAtTheReceiver(t *testing.T) {
	g := newMetaGroup(t)
	g.forge(0, "abc\u202edef", "")
	g.forge(0, strings.Repeat("я", MaxGroupName+1), "")
	// a good name in a body over the limit: only the size says no (the rest is a field nobody knows)
	big, err := proto.Marshal(&GroupMetaBody{Name: "в большом теле"})
	if err != nil {
		t.Fatal(err)
	}
	big = protowire.AppendTag(big, 15, protowire.BytesType)
	big = protowire.AppendBytes(big, make([]byte, MaxGroupMetaBody))
	raw, _, err := g.logs[0].AppendKept(g.c, Draft{Kind: KindGroupMeta, Body: big})
	if err != nil {
		t.Fatal(err)
	}
	g.spread(raw)
	g.want("", "", "records outside the limits")
}

func TestGroupMetaOnlyInAGroup(t *testing.T) {
	a, b := newAccount(t), newAccount(t)
	l := replica(t, a)
	if err := l.Open(DM(a.id, b.id)); err != nil {
		t.Fatal(err)
	}
	c := DM(a.id, b.id)
	if _, _, err := l.AppendGroupMeta(c, "имя", ""); err == nil {
		t.Error("a direct chat takes a group meta record")
	}
}

// A rebuild (a membership change that sits before applied events) keeps the name.
func TestGroupMetaSurvivesARebuild(t *testing.T) {
	g := newMetaGroup(t, "member")
	g.rename(0, "устойчивое", "оп")
	for _, l := range g.logs {
		l.mu.Lock()
		_, err := l.rebuildLocked(g.c, l.bc(g.c.ID))
		l.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	}
	g.want("устойчивое", "оп", "after a rebuild")
}

// A node that stored the record before it knew the kind applies it once it does (group-meta.md §5):
// its stored views have no record and its log says it was written by such a build.
func TestGroupMetaStoredByAnOlderBuildApplies(t *testing.T) {
	g := newMetaGroup(t, "member")
	g.rename(0, "после обновления", "")
	l := g.logs[1]
	l.mu.Lock()
	bc := l.bc(g.c.ID)
	meta := l.loadMeta(bc, g.c)
	meta.Gen = 0
	err := l.saveMeta(bc, meta)
	if err == nil {
		err = l.st.Delete(groupMetaKey(bc))
	}
	delete(l.upgraded, bc)
	l.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	g.want("после обновления", "", "the first read after the update")
}

// A group that is forgotten leaves no name behind.
func TestGroupMetaIsDroppedWithTheGroup(t *testing.T) {
	g := newMetaGroup(t)
	g.rename(0, "забудется", "")
	l := g.logs[0]
	if err := l.Drop(g.c); err != nil {
		t.Fatal(err)
	}
	if m, ok := l.GroupMeta(g.c); ok {
		t.Errorf("the name %q outlived the group", m.Name)
	}
}

// The signature covers the hash of the body, so whoever passes events on can send a copy without it.
// Such a copy, come first, must not hide the record: the full one counts when it comes, by the rights
// of its place.
func TestGroupMetaFullCopyAfterAStrippedOne(t *testing.T) {
	g := newMetaGroup(t, "member", "member")
	strip := func(raw []byte) []byte {
		e, _, err := Decode(raw)
		if err != nil {
			t.Fatal(err)
		}
		out, err := Encode(Strip(e))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	raw, _, err := g.logs[0].AppendGroupMeta(g.c, "настоящее имя", "")
	if err != nil {
		t.Fatal(err)
	}
	ingestAll(g.logs[1], g.c, [][]byte{strip(raw)})
	ingestAll(g.logs[1], g.c, [][]byte{raw})
	ingestAll(g.logs[2], g.c, [][]byte{raw})
	g.want("настоящее имя", "", "the stripped copy came first")
	// the same trick gives no effect to a record without the right
	forged, _, err := g.logs[2].AppendKept(g.c, Draft{Kind: KindGroupMeta, Body: encodeBody(&GroupMetaBody{Name: "подмена"})})
	if err != nil {
		t.Fatal(err)
	}
	ingestAll(g.logs[1], g.c, [][]byte{strip(forged), forged})
	ingestAll(g.logs[0], g.c, [][]byte{strip(forged), forged})
	g.want("настоящее имя", "", "a stripped and then full record without the right")
}

// strippedCopy is an event without its body, which anybody who has it can make: the signature
// covers the hash of the body.
func strippedCopy(t *testing.T, raw []byte) []byte {
	t.Helper()
	e, _, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Encode(Strip(e))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A copy without a body must not take the place of the record: nothing of it is stored, so the sync
// with an honest member still asks for the record and gets it.
func TestGroupMetaAStrippedCopyDoesNotStopTheSync(t *testing.T) {
	g := newMetaGroup(t, "member")
	owner, other := g.logs[0], g.logs[1]
	raw, _, err := owner.AppendGroupMeta(g.c, "настоящее имя", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, kept, _ := other.Ingest(g.c, strippedCopy(t, raw)); kept {
		t.Error("the copy without a body was taken")
	}
	// the member asks the owner for what it lacks
	groups := Resolver(func(id ConvID) (Conv, bool) { return g.c, id == g.c.ID })
	replies := owner.HandleSync(g.who[1].id, other.Want(g.c), groups)
	if len(replies) == 0 {
		t.Fatal("the stand is wrong or the member claims to have the record: the owner sends nothing")
	}
	for _, reply := range replies {
		enc, err := EncodeSync(reply)
		if err != nil {
			t.Fatal(err)
		}
		m, err := DecodeSync(enc)
		if err != nil {
			t.Fatal(err)
		}
		other.HandleSync(g.who[0].id, m, groups)
	}
	g.want("настоящее имя", "", "after the sync")
}

// One author signs two records in one place (a forked replica of the account): every member shows
// the same one, whatever the order they came in, before and after a rebuild.
func TestGroupMetaForksOfOneAuthorConverge(t *testing.T) {
	g := newMetaGroup(t, "member", "member")
	twin := groupReplica(t, g.who[0], g.rules)
	if err := twin.Open(g.c); err != nil {
		t.Fatal(err)
	}
	ingestAll(twin, g.c, g.history)
	x, _, err := g.logs[0].AppendGroupMeta(g.c, "развилка А", "")
	if err != nil {
		t.Fatal(err)
	}
	y, _, err := twin.AppendGroupMeta(g.c, "развилка Б", "")
	if err != nil {
		t.Fatal(err)
	}
	ingestAll(g.logs[1], g.c, [][]byte{x, y})
	ingestAll(g.logs[2], g.c, [][]byte{y, x})
	name := func(l *Log) string {
		m, _ := l.GroupMeta(g.c)
		return m.Name
	}
	one, two := name(g.logs[1]), name(g.logs[2])
	if one == "" || one != two {
		t.Fatalf("the members show %q and %q", one, two)
	}
	for _, l := range g.logs[1:] {
		l.mu.Lock()
		_, err := l.rebuildLocked(g.c, l.bc(g.c.ID))
		l.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		if got := name(l); got != one {
			t.Errorf("after a rebuild: %q, before: %q", got, one)
		}
	}
}

// A record that comes before the change of role that allows it counts once the change arrives.
func TestGroupMetaBeforeTheGrantCountsAfterIt(t *testing.T) {
	g := newMetaGroup(t, "member", "member")
	def, _, err := g.logs[0].AppendRole(g.c, &RoleDef{Id: "editor", Rank: 20, Perms: PermSend | PermManageGroup})
	if err != nil {
		t.Fatal(err)
	}
	g.spread(def)
	grant := member(t, g.logs[0], g.c, &MemberBody{Action: MemberRole, Member: g.who[1].pub, Role: "editor"})
	ingestAll(g.logs[1], g.c, [][]byte{grant})
	rename, _, err := g.logs[1].AppendGroupMeta(g.c, "от нового редактора", "")
	if err != nil {
		t.Fatal(err)
	}
	// the third member gets the rename first
	ingestAll(g.logs[2], g.c, [][]byte{rename, grant})
	if m, ok := g.logs[2].GroupMeta(g.c); !ok || m.Name != "от нового редактора" {
		t.Errorf("a member that got the rename before the grant shows %v %q", ok, m.Name)
	}
}

// A demotion that stands before a rename in the log and comes after it takes the rename back: the
// rebuild leaves nothing of what the demoted one wrote, whether or not there was a name before.
func TestGroupMetaOfOneDemotedEarlierIsTakenBack(t *testing.T) {
	for _, before := range []string{"", "прежнее"} {
		t.Run("before "+before, func(t *testing.T) {
			g := newMetaGroup(t, "member", "member")
			def, _, err := g.logs[0].AppendRole(g.c, &RoleDef{Id: "editor", Rank: 20, Perms: PermSend | PermManageGroup})
			if err != nil {
				t.Fatal(err)
			}
			g.spread(def)
			g.spread(member(t, g.logs[0], g.c, &MemberBody{Action: MemberRole, Member: g.who[1].pub, Role: "editor"}))
			if before != "" {
				g.rename(0, before, "")
			}
			// the editor writes several records first, so that the last one stands later than a
			// demotion the owner signs without having seen any of them
			var own [][]byte
			for range 3 {
				raw, _, err := g.logs[1].AppendGroupMeta(g.c, "черновик редактора", "")
				if err != nil {
					t.Fatal(err)
				}
				own = append(own, raw)
			}
			last, _, err := g.logs[1].AppendGroupMeta(g.c, "имя редактора", "")
			if err != nil {
				t.Fatal(err)
			}
			own = append(own, last)
			third := g.logs[2]
			ingestAll(third, g.c, own)
			if m, ok := third.GroupMeta(g.c); !ok || m.Name != "имя редактора" {
				t.Fatalf("the stand: the third member shows %v %q before the demotion", ok, m.Name)
			}
			demotion := member(t, g.logs[0], g.c, &MemberBody{Action: MemberRole, Member: g.who[1].pub, Role: "member"})
			ingestAll(third, g.c, [][]byte{demotion})
			m, ok := third.GroupMeta(g.c)
			// the records of the editor that stand before the demotion keep their effect; the last
			// one stands after it
			if ok && m.Name == "имя редактора" {
				t.Fatalf("the name of one demoted earlier stays: %q", m.Name)
			}
			ingestAll(g.logs[0], g.c, own)
			want, wantOK := g.logs[0].GroupMeta(g.c)
			if ok != wantOK || m.Name != want.Name {
				t.Fatalf("the third member shows %v %q, the owner %v %q", ok, m.Name, wantOK, want.Name)
			}
		})
	}
}

// A name that shows nothing is no name, and no line or paragraph separator is part of a name or of a
// description. The list is fixed by the specification, so every build gives the same verdict.
func TestGroupMetaInvisibleNamesAndSeparators(t *testing.T) {
	for _, name := range []string{"\u200b", "\u200d\u200b", "\u200e\u200f", "\u2060", "\ufeff", "\u3164", "\u115f\u1160", "\u00ad", "\U000e0041", "\u200b \u200b",
		"две\u2028строки", "два\u2029абзаца"} {
		if ValidGroupMeta(name, "") {
			t.Errorf("name %+q taken", name)
		}
	}
	for _, desc := range []string{"a\u2028b", "a\u2029b"} {
		if ValidGroupMeta("имя", desc) {
			t.Errorf("description %+q taken", desc)
		}
	}
	// joiners inside a visible name stay: emoji sequences are written with them
	for _, name := range []string{"👩\u200d💻 команда", "a\u200bb", "❤\ufe0f", "—"} {
		if !ValidGroupMeta(name, "") {
			t.Errorf("name %+q refused", name)
		}
	}
}
