package convlog

import (
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/pkg/api/types"
	"google.golang.org/protobuf/proto"
)

// forgeAt is an event of a by hand, numbered and stamped as its author likes.
func forgeAt(t *testing.T, a account, c Conv, seq, lamport uint64, tsMs int64, text string) []byte {
	t.Helper()
	body, _ := proto.Marshal(&MsgBody{Text: text})
	e := &Event{Conv: c.ID[:], Author: a.pub, Seq: seq, Lamport: lamport, TsMs: tsMs, Kind: KindMsg, Body: body}
	if err := Sign(e, func(m []byte) ([]byte, error) { return signWith(a, m), nil }); err != nil {
		t.Fatal(err)
	}
	raw, err := Encode(e)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// A member in a timeout stays in the group but what they write meanwhile is refused everywhere,
// placed before the timeout or not; once it ends they write again. Lifting it early keeps refused
// what came meanwhile. Only who may remove members times out, and only a lower rank.
func TestTimeouts(t *testing.T) {
	f, m, x := newAccount(t), newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("to1")
	lf, lm, lx := groupReplica(t, f, rules), groupReplica(t, m, rules), groupReplica(t, x, rules)
	all := []*Log{lf, lm, lx}
	spread := func(raw []byte) {
		for _, l := range all {
			_, _, _ = l.Ingest(c, raw)
		}
	}
	spread(member(t, lf, c, roster(f, "owner", m, "moderator", x, "member")))
	before, _ := say(t, lx, c, "before")
	spread(before)
	until := time.Now().Add(10 * time.Minute).Unix()
	if _, _, err := lx.AppendKept(c, Draft{Kind: KindMember, Body: mustBody(t, &MemberBody{Action: MemberTimeout, Member: m.pub, Until: until})}); err != nil {
		t.Fatal(err)
	}
	spread(member(t, lm, c, &MemberBody{Action: MemberTimeout, Member: x.pub, Until: until, UptoSeq: lm.AuthorSeq(c, x.id)}))
	if _, _, err := lx.AppendMessage(c, "during", 0, "", EventID{}, EventID{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("a member in a timeout wrote: %v", err)
	}
	if r := lx.RightsOf(c, x.id); r.Send || r.React || !r.Member {
		t.Fatalf("rights in a timeout: %+v", r)
	}
	if lf.TimeoutOf(c, x.id) != until {
		t.Fatal("the timeout's end is not known")
	}
	// written by hand, placed before the timeout in the log's order
	sneak := forgeAt(t, x, c, 10, 1, time.Now().UnixMilli(), "sneaked in")
	spread(sneak)
	for _, l := range all {
		if texts(t, l, c)["sneaked in"] {
			t.Fatal("a message written during the timeout was let in")
		}
		if !texts(t, l, c)["before"] || !l.Participant(c, x.id) {
			t.Fatal("the timeout took what came before, or the member")
		}
	}
	// the moderator does not time out the owner, and a member nobody
	spread(member(t, lm, c, &MemberBody{Action: MemberTimeout, Member: f.pub, Until: until}))
	if lf.TimeoutOf(c, f.id) != 0 {
		t.Fatal("a moderator timed out the owner")
	}
	if lf.TimeoutOf(c, m.id) != 0 {
		t.Fatal("a member timed out a moderator")
	}
	// lifted: they write again; what came meanwhile stays out
	spread(member(t, lm, c, &MemberBody{Action: MemberTimeout, Member: x.pub, Until: time.Now().Unix() - 1, UptoSeq: lm.AuthorSeq(c, x.id)}))
	after, _ := say(t, lx, c, "after")
	spread(after)
	for _, l := range all {
		got := texts(t, l, c)
		if !got["after"] || got["sneaked in"] {
			t.Fatalf("after the lift: %v", got)
		}
	}
	// the moderation log has it
	var acts []string
	for _, e := range lf.ModLog(c, 0) {
		acts = append(acts, e.Action)
	}
	if len(acts) < 3 || acts[0] != "timeoutLifted" || acts[1] != "timeout" || acts[len(acts)-1] != "roster" {
		t.Fatalf("moderation log: %v", acts)
	}
}

func mustBody(t *testing.T, b *MemberBody) []byte {
	t.Helper()
	raw, err := proto.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// In a private group a member's own join counts only with an invitation that lets them in by
// itself; one that asks for approval does not, and neither does none at all. Who may let members
// in still admits the newcomer.
func TestSelfJoinTakesAnInvitation(t *testing.T) {
	f, s1, s2, s3 := newAccount(t), newAccount(t), newAccount(t), newAccount(t)
	rules := testRules{founder: f.id, private: true}
	c := Group("sj1")
	lf := groupReplica(t, f, rules)
	member(t, lf, c, roster(f, "owner"))
	exp := time.Now().Add(time.Hour).Unix()
	if _, _, err := lf.AppendInvite(c, &InviteDef{N: nonce(5), Exp: exp}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := lf.AppendInvite(c, &InviteDef{N: nonce(6), Exp: exp, Approval: true}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		a   account
		via string
		in  bool
	}{{s1, "", false}, {s2, nonce(6), false}, {s3, nonce(5), true}} {
		l := groupReplica(t, tc.a, rules)
		for _, raw := range eventsOf(t, lf, c) {
			_, _, _ = l.Ingest(c, raw)
		}
		raw := member(t, l, c, &MemberBody{Action: MemberJoin, Member: tc.a.pub, Via: tc.via})
		_, _, _ = lf.Ingest(c, raw)
		if lf.Participant(c, tc.a.id) != tc.in {
			t.Fatalf("self-join via %q: in %v, want %v", tc.via, !tc.in, tc.in)
		}
	}
	// admitted by the owner, with the approval invitation: in
	member(t, lf, c, &MemberBody{Action: MemberJoin, Member: s2.pub, Via: nonce(6)})
	if !lf.Participant(c, s2.id) {
		t.Fatal("the owner could not admit with an approval invitation")
	}
}

// eventsOf is every event l has of c, for a newcomer's replica.
func eventsOf(t *testing.T, l *Log, c Conv) [][]byte {
	t.Helper()
	var out [][]byte
	for _, en := range mustFind(t, l, memberPrefix(l.bc(c.ID))) {
		out = append(out, en)
	}
	return out
}

func mustFind(t *testing.T, l *Log, prefix []byte) [][]byte {
	t.Helper()
	entries, err := l.st.FindValues(prefix, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := make([][]byte, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Value)
	}
	return out
}

// An announcement (IHave) of a member who holds more of an author than we do brings a Want, and
// that Want brings what we lacked; an announcement of what we hold already brings nothing.
func TestAnnouncementsMendALostPush(t *testing.T) {
	f, x, y := newAccount(t), newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("lazy1")
	lf, lx, ly := groupReplica(t, f, rules), groupReplica(t, x, rules), groupReplica(t, y, rules)
	groups := func(id ConvID) (Conv, bool) { return c, id == c.ID }
	r := member(t, lf, c, roster(f, "owner", x, "member", y, "member"))
	ingest(t, lx, c, r)
	ingest(t, ly, c, r)
	var raws [][]byte
	for _, s := range []string{"one", "two", "three"} {
		raw, _ := say(t, lf, c, s)
		raws = append(raws, raw)
	}
	ingest(t, lx, c, raws...)
	ingest(t, ly, c, raws[0]) // the pushes of "two" and "three" to y were lost

	roundTrip := func(m *Sync) *Sync {
		raw, err := EncodeSync(m)
		if err != nil {
			t.Fatal(err)
		}
		out, err := DecodeSync(raw)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	replies := ly.HandleSync(x.id, roundTrip(lx.Announce(c, []types.PeerID{f.id})), groups)
	if len(replies) != 1 || replies[0].GetWant() == nil {
		t.Fatalf("an announcement of more brought %v", replies)
	}
	for _, ans := range lx.HandleSync(y.id, roundTrip(replies[0]), groups) {
		ly.HandleSync(x.id, roundTrip(ans), groups)
	}
	if got := texts(t, ly, c); !got["two"] || !got["three"] {
		t.Fatalf("after the announcement: %v", got)
	}
	if again := ly.HandleSync(x.id, roundTrip(lx.Announce(c, []types.PeerID{f.id})), groups); len(again) != 0 {
		t.Fatalf("an announcement of what is held brought %v", again)
	}
}

// A timeout ends at most maxTimeout after it was given, whatever end the event names: only the
// app's form kept to the 28 days, and a modified client could mute a member for good.
func TestTimeoutIsCapped(t *testing.T) {
	f, m, x := newAccount(t), newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("to-cap")
	lf, lm := groupReplica(t, f, rules), groupReplica(t, m, rules)
	ingest(t, lm, c, member(t, lf, c, roster(f, "owner", m, "moderator", x, "member")))
	year := time.Now().Add(365 * 24 * time.Hour).Unix()
	raw := member(t, lm, c, &MemberBody{Action: MemberTimeout, Member: x.pub, Until: year})
	ingest(t, lf, c, raw)
	got := lf.TimeoutOf(c, x.id)
	if got == 0 || got > time.Now().Unix()+maxTimeout+60 {
		t.Fatalf("a timeout of a year ends at %d, want at most %d", got, time.Now().Unix()+maxTimeout)
	}
}

// JoinedVia answers "is this peer in with this invitation": by their own join (a link taken at once) or by
// the owner's join of them (a request let in), whichever the log holds. Not by a join of another peer with
// the same invitation, not by one made with another invitation, not by a copy with no join at all.
func TestJoinedViaCountsTheOwnersJoinOfThePeer(t *testing.T) {
	f, s1, s2, s3 := newAccount(t), newAccount(t), newAccount(t), newAccount(t)
	rules := testRules{founder: f.id, private: true}
	c := Group("jv1")
	lf := groupReplica(t, f, rules)
	member(t, lf, c, roster(f, "owner"))
	exp := time.Now().Add(time.Hour).Unix()
	if _, _, err := lf.AppendInvite(c, &InviteDef{N: nonce(5), Exp: exp}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := lf.AppendInvite(c, &InviteDef{N: nonce(6), Exp: exp, Approval: true}); err != nil {
		t.Fatal(err)
	}
	if lf.JoinedVia(c, s1.id, nonce(5)) {
		t.Fatal("no join yet, and JoinedVia says yes")
	}
	// s1 takes the open link on their own
	l1 := groupReplica(t, s1, rules)
	for _, raw := range eventsOf(t, lf, c) {
		_, _, _ = l1.Ingest(c, raw)
	}
	raw := member(t, l1, c, &MemberBody{Action: MemberJoin, Member: s1.pub, Via: nonce(5)})
	_, _, _ = lf.Ingest(c, raw)
	// s2 asks, the owner lets them in
	member(t, lf, c, &MemberBody{Action: MemberJoin, Member: s2.pub, Via: nonce(6)})
	for _, tc := range []struct {
		name string
		who  account
		via  string
		want bool
	}{
		{"own join", s1, nonce(5), true},
		{"the owner's join of them", s2, nonce(6), true},
		{"another invitation than the join's", s1, nonce(6), false},
		{"the owner's join, asked with the wrong invitation", s2, nonce(5), false},
		{"somebody else with the same invitation", s3, nonce(5), false},
		{"somebody else with the approval invitation", s3, nonce(6), false},
	} {
		if got := lf.JoinedVia(c, tc.who.id, tc.via); got != tc.want {
			t.Fatalf("%s: JoinedVia = %v, want %v", tc.name, got, tc.want)
		}
	}
}
