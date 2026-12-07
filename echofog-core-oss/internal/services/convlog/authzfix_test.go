package convlog

// 1112 GROUP-AUTHZ-FIX: a moderator's deletion erases later, a thread name is held to its channel, unban and
// revocation to the rank of who they undo, and copies that got the same events in any order agree.

import (
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
)

func (w *authzWorld) messageOf(l *Log, id EventID) string {
	m, ok := l.Message(w.c, id)
	return fmt.Sprintf("%v %q %v %q", ok, m.Text, m.Deleted, m.ThreadTitle)
}

// storedBody reports whether l still stores the text of some event.
func (w *authzWorld) storedBody(l *Log, text string) bool {
	entries, err := l.st.FindValues(bs(pfxEvent+l.bc(w.c.ID)+"/"), 0) // what is handed on goes without it
	if err != nil {
		w.t.Fatal(err)
	}
	for _, en := range entries {
		if strings.Contains(string(en.Value), text) {
			return true
		}
	}
	return false
}

func TestAModeratorsDeletionErasesLater(t *testing.T) {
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
	now = now.Add(eraseAfter + time.Hour)
	if m, _ := l.Message(w.c, id); !m.Deleted {
		t.Fatalf("not deleted: %+v", m)
	}
	if w.storedBody(l, "harsh words") {
		t.Fatal("still stored past the term")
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

// A member who floods operations on messages nobody holds fills their own budget and no more; a message that
// comes frees the room, and what was refused is taken when it is offered again.
func TestOperationsOnNothingAreBoundedPerAuthor(t *testing.T) {
	w := newAuthz(t)
	react := func(l *Log, target EventID) []byte {
		raw, _, err := l.AppendKept(w.c, Draft{Kind: KindReact, Target: target, Body: encodeBody(&ReactBody{Emoji: "+", On: true})})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	rawMsg, msg := say(t, w.lo, w.c, "held back")
	flood := [][]byte{react(w.lx, msg)}
	for i := 1; i < 10000; i++ {
		var nothing EventID
		binary.BigEndian.PutUint32(nothing[:], uint32(i))
		flood = append(flood, react(w.lx, nothing))
	}
	l := w.receiver()
	before := l.Kept(w.c)
	refused := 0
	for _, raw := range flood {
		if _, _, err := l.Ingest(w.c, raw); errors.Is(err, ErrQuota) {
			refused++
		}
	}
	if got := l.Kept(w.c) - before; got != MaxWaitingPerAuthor || refused != len(flood)-MaxWaitingPerAuthor {
		t.Fatalf("kept %d, refused %d", got, refused)
	}
	// a refused one is not kept in any way: the version vector stops before it, so sync asks for it again
	refusedOne, _, err := Decode(flood[MaxWaitingPerAuthor])
	if err != nil {
		t.Fatal(err)
	}
	meta := l.loadMeta(l.bc(w.c.ID), w.c)
	if x := peerHex(w.x.id); meta.VV[x] != refusedOne.Seq-1 || meta.Max[x] != refusedOne.Seq-1 {
		t.Fatalf("held %d, up to %d; the first refused is %d", meta.VV[x], meta.Max[x], refusedOne.Seq)
	}
	other := react(w.ly, msg) // of a copy without the message: another author has their own budget
	if _, _, err := l.Ingest(w.c, other); err != nil {
		t.Fatalf("another author: %v", err)
	}
	if _, _, err := l.Ingest(w.c, rawMsg); err != nil {
		t.Fatal(err)
	}
	if _, fresh, err := l.Ingest(w.c, flood[MaxWaitingPerAuthor]); err != nil || !fresh {
		t.Fatalf("offered again after room was made: %v %v", fresh, err)
	}
}

// oldDefinition is raw without what it saw, as a build before this one signed it.
func oldDefinition(t *testing.T, a account, raw []byte) []byte {
	e, _, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	var b MemberBody
	if err := proto.Unmarshal(e.Body, &b); err != nil {
		t.Fatal(err)
	}
	b.Seen = nil
	e.Body, e.BodyHash = encodeBody(&b), nil
	e.Sig = ed25519.Sign(a.priv, signedBytes(e))
	out, err := Encode(e)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestADefinitionWithoutWhatItSawTakesNothingBack(t *testing.T) {
	w := newAuthz(t)
	ban := member(t, w.la, w.c, &MemberBody{Action: MemberBan, Member: w.x.pub})
	w.spread(ban)
	def := member(t, w.lo, w.c, &MemberBody{Action: MemberDefine, Def: &RoleDef{Id: "admin", Perms: PermSend}})
	l := w.receiver(oldDefinition(t, w.owner, def))
	if got := l.Roles(w.c); len(got) == 0 {
		t.Fatal("no roles")
	}
	if got := len(l.Banned(w.c)); got != 2 {
		t.Fatalf("banned %d: what the admin did before is undone", got)
	}
}

// A definition that takes rights says so even when no holder had used them: what a holder writes unheard of does
// not count.
func TestARightNobodyHadUsedIsTakenToo(t *testing.T) {
	w := newAuthz(t)
	late := member(t, w.la, w.c, &MemberBody{Action: MemberBan, Member: w.y.pub})
	first, _ := say(t, w.lo, w.c, "so that the definition stands after")
	second, _ := say(t, w.lo, w.c, "what the admin writes meanwhile")
	narrowed := member(t, w.lo, w.c, &MemberBody{Action: MemberDefine, Def: &RoleDef{Id: "admin", Perms: PermSend}})
	l := w.receiver(late, first, second, narrowed)
	if got := len(l.Banned(w.c)); got != 1 {
		t.Fatalf("banned %d: the late ban counts", got)
	}
}

// The arrival of a message something waited for applies what waited and no more: the conversation is not
// computed again.
func TestWhatWaitedIsAppliedWithoutARebuild(t *testing.T) {
	w := newAuthz(t)
	raw, id := say(t, w.ly, w.c, "overtaken")
	if _, _, err := w.lx.Ingest(w.c, raw); err != nil {
		t.Fatal(err)
	}
	react, _, err := w.lx.AppendReact(w.c, id, "+", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.la.Ingest(w.c, raw); err != nil {
		t.Fatal(err)
	}
	pin, pinID, err := w.la.AppendKept(w.c, Draft{Kind: KindPin, Target: id, Body: encodeBody(&PinBody{On: true})})
	if err != nil {
		t.Fatal(err)
	}
	for _, live := range []bool{true, false} {
		l := w.receiver(react, pin)
		rebuilt := false
		l.OnChange(func(ch Change) { rebuilt = rebuilt || ch.Rebuilt })
		if _, _, err := l.ingest(w.c, raw, live); err != nil {
			t.Fatal(err)
		}
		l.RebuildIfNeeded(w.c)
		m, ok := l.Message(w.c, id)
		if rebuilt || !ok || !m.Pinned || len(m.Reactions) != 1 || !l.Accepted(w.c, pinID) {
			t.Fatalf("live %v: rebuilt %v, found %v, pinned %v, reactions %d", live, rebuilt, ok, m.Pinned, len(m.Reactions))
		}
	}
}

// A definition takes back only what needed a right it took: what the holder did unheard of with a right they keep
// still counts.
func TestADefinitionLeavesWhatNeededARightItKept(t *testing.T) {
	w := newAuthz(t)
	pin, _, err := w.la.AppendPin(w.c, w.msg, true)
	if err != nil {
		t.Fatal(err)
	}
	ban := member(t, w.la, w.c, &MemberBody{Action: MemberBan, Member: w.y.pub})
	first, _ := say(t, w.lo, w.c, "so that the definition stands after")
	second, _ := say(t, w.lo, w.c, "what the admin writes meanwhile")
	narrowed := member(t, w.lo, w.c, &MemberBody{Action: MemberDefine,
		Def: &RoleDef{Id: "admin", Perms: PermAll &^ (PermManageGroup | PermBan)}})
	l := w.receiver(pin, ban, first, second, narrowed)
	if got := len(l.Banned(w.c)); got != 1 {
		t.Fatalf("banned %d: the late ban counts", got)
	}
	pins, err := l.Pins(w.c)
	if err != nil || len(pins) != 1 {
		t.Fatalf("pins %d %v: a right that was kept is taken back too", len(pins), err)
	}
}
