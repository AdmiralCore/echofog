package convlog

import "testing"

// A founder who handed the group over and was banned cannot start the history anew: a roster signed
// after the ban's last number and placed before the first one does not stand.
func TestAFormerFounderCannotStartTheHistoryAnew(t *testing.T) {
	f, o, x := newAccount(t), newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-roster")
	lf, lo := groupReplica(t, f, rules), groupReplica(t, o, rules)
	first := member(t, lf, c, roster(f, "owner", o, "admin", x, "member"))
	ingest(t, lo, c, first)
	hand := member(t, lf, c, &MemberBody{Action: MemberRole, Member: o.pub, Role: "owner"})
	ingest(t, lo, c, hand)
	ban := member(t, lo, c, &MemberBody{Action: MemberBan, Member: f.pub, UptoSeq: lo.AuthorSeq(c, f.id)})
	// a second roster, numbered after the ban's last one, placed with the first
	anew := forgeAny(t, f, c, KindMember, 3, lamportOf(t, first), &MemberBody{Action: MemberRoster,
		Roster: []*RosterEntry{{Member: f.pub, Role: "owner"}}})
	// of the two places at one clock the id decides: try until the forged one sorts first
	_, firstID, _ := Decode(first)
	for ts := int64(2); ; ts++ {
		if _, id, _ := Decode(anew); id.String() < firstID.String() {
			break
		}
		anew = forgeDated(t, f, c, 3, lamportOf(t, first), ts, &MemberBody{Action: MemberRoster,
			Roster: []*RosterEntry{{Member: f.pub, Role: "owner"}}})
	}
	l, got := converge(t, rules, c, newAccount(t), []account{f, o, x}, [][]byte{first, hand, ban, anew})
	if l.Participant(c, f.id) || !l.Participant(c, o.id) || !l.Participant(c, x.id) {
		t.Fatalf("the former founder started the history anew:\n%s", got)
	}
}

// The full copy that follows a bodyless one is held to the same rights as one that came first.
func TestTheFullCopyOfAMessageIsHeldToItsAuthorsRights(t *testing.T) {
	for name, body := range map[string]*MsgBody{
		"a link":          {Text: "see https://example.org"},
		"a file":          {Text: "f", Metadata: `{"file":1}`},
		"naming all":      {Text: "all of you", All: true},
		"a plain message": {Text: "plain words"},
	} {
		t.Run(name, func(t *testing.T) {
			f, x := newAccount(t), newAccount(t)
			rules := testRules{founder: f.id, channel: true}
			c := Group("g-upgrade-" + name)
			lf := groupReplica(t, f, rules)
			// x may write, and nothing else: no links, no files, no @all
			def := &RoleDef{Id: "writer", Rank: 5, Perms: PermSend}
			first := member(t, lf, c, roster(f, "owner", x, "member"))
			mk := member(t, lf, c, &MemberBody{Action: MemberDefine, Def: def})
			give := member(t, lf, c, &MemberBody{Action: MemberRole, Member: x.pub, Role: "writer"})
			full := forgeAny(t, x, c, KindMsg, 1, 10, body)
			allowed := name == "a plain message"

			for _, stripped := range []bool{false, true} {
				l := groupReplica(t, newAccount(t), rules)
				ingest(t, l, c, first, mk, give)
				if stripped {
					_, _, _ = l.Ingest(c, bodyless(t, full))
				}
				_, _, _ = l.Ingest(c, full)
				l.RebuildIfNeeded(c)
				if shown := texts(t, l, c)[body.Text]; shown != allowed {
					t.Fatalf("bodyless first=%v: shown=%v, want %v", stripped, shown, allowed)
				}
			}
		})
	}
}

// A bodyless edit of a message that is not deleted changes nothing, and the full one that follows it
// applies.
func TestABodylessEditDoesNotEmptyTheMessage(t *testing.T) {
	f, x := newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g-edit")
	lf, lx := groupReplica(t, f, rules), groupReplica(t, x, rules)
	r := member(t, lf, c, roster(f, "owner", x, "member"))
	ingest(t, lx, c, r)
	msg, id := say(t, lx, c, "first words")
	edit, _, err := lx.AppendEdit(c, id, "better words")
	if err != nil {
		t.Fatal(err)
	}
	l := groupReplica(t, newAccount(t), rules)
	ingest(t, l, c, r, msg)
	_, _, _ = l.Ingest(c, bodyless(t, edit))
	if !texts(t, l, c)["first words"] {
		t.Fatalf("the bodyless edit changed the text: %v", texts(t, l, c))
	}
	_, _, _ = l.Ingest(c, edit)
	l.RebuildIfNeeded(c)
	if got := texts(t, l, c); !got["better words"] || got["first words"] {
		t.Fatalf("the full edit did not apply: %v", got)
	}
}

// forgeDated is forgeAny with the author's clock, which changes nothing but the event's id.
func forgeDated(t *testing.T, a account, c Conv, seq, lamport uint64, ts int64, body *MemberBody) []byte {
	t.Helper()
	e := &Event{Conv: c.ID[:], Author: a.pub, Seq: seq, Lamport: lamport, TsMs: ts, Kind: KindMember, Body: encodeBody(body)}
	if err := Sign(e, func(m []byte) ([]byte, error) { return signWith(a, m), nil }); err != nil {
		t.Fatal(err)
	}
	raw, err := Encode(e)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
