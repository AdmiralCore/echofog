package convlog

// 1112 GROUP-AUTHZ-FIX: a moderator's deletion erases later, a thread name is held to its channel, unban and
// revocation to the rank of who they undo, and copies that got the same events in any order agree.

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
)

func (w *authzWorld) messageOf(l *Log, id EventID) string {
	m, ok := l.Message(w.c, id)
	return fmt.Sprintf("%v %q %v %q", ok, m.Text, m.Deleted, m.ThreadTitle)
}

// storedBody reports whether l still stores the text of some event.
func (w *authzWorld) storedBody(l *Log, text string) bool {
	for _, raw := range l.ExportFile(w.c, 1<<24) {
		if strings.Contains(string(raw), text) {
			return true
		}
	}
	return false
}

func TestAModeratorsDeletionErasesAfterADay(t *testing.T) {
	w := newAuthz(t)
	raw, id := say(t, w.ly, w.c, "harsh words")
	w.spread(raw)
	del, _, err := w.la.AppendKept(w.c, Draft{Kind: KindDelete, Target: id})
	if err != nil {
		t.Fatal(err)
	}
	l := w.receiver(raw, del)
	now := time.Now()
	l.SetClock(func() time.Time { return now })
	if m, _ := l.Message(w.c, id); !m.Deleted || m.Text != "" {
		t.Fatalf("not hidden: %+v", m)
	}
	if !w.storedBody(l, "harsh words") {
		t.Fatal("erased at once")
	}
	now = now.Add(25 * time.Hour)
	if m, _ := l.Message(w.c, id); !m.Deleted {
		t.Fatalf("not deleted: %+v", m)
	}
	if w.storedBody(l, "harsh words") {
		t.Fatal("still stored after a day")
	}
}

func TestOnesOwnDeletionErasesAtOnce(t *testing.T) {
	w := newAuthz(t)
	raw, id := say(t, w.ly, w.c, "take it back")
	del, _, err := w.ly.AppendKept(w.c, Draft{Kind: KindDelete, Target: id})
	if err != nil {
		t.Fatal(err)
	}
	if w.storedBody(w.receiver(raw, del), "take it back") {
		t.Fatal("still stored")
	}
}

func TestAThreadNameIsHeldToItsChannel(t *testing.T) {
	w := newAuthz(t)
	ch, _, err := w.lo.AppendChannel(w.c, ChannelSpec{ID: "quiet", Name: "quiet",
		Overrides: []Override{{Role: "admin", Deny: PermDelete}}})
	if err != nil {
		t.Fatal(err)
	}
	w.spread(ch)
	// a role with no right to manage channels, so only the right to delete lets it name a thread
	w.spread(member(t, w.lo, w.c, &MemberBody{Action: MemberDefine, Def: &RoleDef{Id: "admin", Perms: PermSend | PermDelete}}))
	raw, id, err := w.ly.AppendMessageIn(w.c, "quiet", "root", 0, "", EventID{}, EventID{})
	if err != nil {
		t.Fatal(err)
	}
	// the admin has not got the message, so its own copy lets the name out
	title, _, err := w.la.AppendKept(w.c, Draft{Kind: KindThread, Target: id, Body: encodeBody(&ThreadBody{Title: "named"})})
	if err != nil {
		t.Fatal(err)
	}
	l := w.receiver(raw, title)
	if m, _ := l.Message(w.c, id); m.ThreadTitle != "" {
		t.Fatalf("named: %q", m.ThreadTitle)
	}
}

func TestUnbanAndRevocationAreHeldToRank(t *testing.T) {
	ids := newAuthz(t)
	owner, boss, mod := ids.owner, ids.admin, ids.x
	s := newMemberState()
	s.roles[owner.id] = Role{Name: "owner", Rank: ownerRank, Perms: PermAll}
	s.roles[boss.id] = Role{Name: "boss", Rank: 50, Perms: PermBan | PermInvite | PermManageRoles}
	s.roles[mod.id] = Role{Name: "mod", Rank: 10, Perms: PermBan | PermManageRoles}
	c := ids.c
	if !s.step(ids.rules, c, boss.id, pos{}, &MemberBody{Action: MemberBan, Member: ids.y.pub}) {
		t.Fatal("ban")
	}
	if s.step(ids.rules, c, mod.id, pos{}, &MemberBody{Action: MemberUnban, Member: ids.y.pub}) {
		t.Fatal("a lower rank lifted the ban")
	}
	if !s.step(ids.rules, c, owner.id, pos{}, &MemberBody{Action: MemberUnban, Member: ids.y.pub}) {
		t.Fatal("unban by a higher rank")
	}
	n := strings.Repeat("ab", 16)
	if !s.invite(ids.rules, boss.id, pos{}, &InviteDef{N: n, Exp: 1}) {
		t.Fatal("invite")
	}
	if s.invite(ids.rules, mod.id, pos{}, &InviteDef{N: n, Exp: 1, Revoked: true}) {
		t.Fatal("a lower rank revoked the invitation")
	}
	if !s.invite(ids.rules, owner.id, pos{}, &InviteDef{N: n, Exp: 1, Revoked: true}) {
		t.Fatal("revoke by a higher rank")
	}
}

// Copies that got the same events in any order show the same.
func TestCopiesConvergeInAnyOrder(t *testing.T) {
	w := newAuthz(t)
	ch, _, err := w.lo.AppendChannel(w.c, ChannelSpec{ID: "quiet", Name: "quiet",
		Overrides: []Override{{Role: "admin", Deny: PermDelete}}})
	if err != nil {
		t.Fatal(err)
	}
	w.spread(ch)
	m1, id1, err := w.ly.AppendMessageIn(w.c, "quiet", "kept", 0, "", EventID{}, EventID{})
	if err != nil {
		t.Fatal(err)
	}
	m2, id2 := say(t, w.ly, w.c, "second")
	w.spread(m1)
	w.spread(m2)
	w.base = w.base[:len(w.base)-2]
	op := func(l *Log, d Draft) []byte {
		raw, _, err := l.AppendKept(w.c, d)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	denied := op(w.la, Draft{Kind: KindDelete, Target: id1})
	allowed := op(w.la, Draft{Kind: KindDelete, Target: id2})
	title, _, err := w.ly.AppendThreadTitle(w.c, id1, "mine")
	if err != nil {
		t.Fatal(err)
	}
	narrowed := member(t, w.lo, w.c, &MemberBody{Action: MemberDefine, Def: &RoleDef{Id: "admin", Perms: PermSend}})
	events := [][]byte{m1, m2, denied, allowed, title, narrowed}
	view := func(l *Log) string {
		l.RebuildIfNeeded(w.c)
		return w.state(l) + w.messageOf(l, id1) + w.messageOf(l, id2)
	}
	want := view(w.receiver(events...))
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 24 && !t.Failed(); i++ {
		order := r.Perm(len(events))
		var in [][]byte
		for _, k := range order {
			in = append(in, events[k])
		}
		t.Run(fmt.Sprint(order), func(st *testing.T) { // its copy goes with it
			w.t = st
			if got := view(w.receiver(in...)); got != want {
				st.Fatalf("%s\nwant\n%s", got, want)
			}
		})
		w.t = t
	}
}

// A reaction that outran its message does not keep the message from being told of as it comes.
func TestAMessageAnOperationWaitedForIsStillNews(t *testing.T) {
	w := newAuthz(t)
	raw, id := say(t, w.ly, w.c, "late to arrive")
	if _, _, err := w.lx.Ingest(w.c, raw); err != nil {
		t.Fatal(err)
	}
	react, _, err := w.lx.AppendReact(w.c, id, "+", true)
	if err != nil {
		t.Fatal(err)
	}
	l := w.receiver(react)
	var told []Message
	l.OnChange(func(ch Change) { told = append(told, ch.Messages...) })
	if _, _, err := l.Ingest(w.c, raw); err != nil {
		t.Fatal(err)
	}
	for _, m := range told {
		if m.ID == id.String() && len(m.Reactions) == 1 {
			return
		}
	}
	t.Fatalf("told %+v", told)
}
