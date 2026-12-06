package convlog

import "testing"

// A broadcast channel is a read-only one with its own look: only managers post, everybody reacts and comments under a
// post (a thread), and a change of the type moves the same rights with it on every node.
func TestBroadcastChannelRights(t *testing.T) {
	f, x := newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("broadcast")
	lf, lx := groupReplica(t, f, rules), groupReplica(t, x, rules)
	ingest(t, lx, c, member(t, lf, c, roster(f, "owner", x, "member")))

	raw, _, err := lf.AppendChannel(c, ChannelSpec{ID: "news", Name: "News", Broadcast: true}) // read_only not given: the type implies it
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, lx, c, raw)
	for name, l := range map[string]*Log{"owner": lf, "member": lx} {
		ch, ok := l.ChannelOf(c, "news")
		if !ok || !ch.Broadcast || !ch.ReadOnly {
			t.Fatalf("%s sees %+v", name, ch)
		}
	}

	if _, _, err := lx.AppendMessageIn(c, "news", "a reader posts", 0, "", EventID{}, EventID{}); err != ErrForbidden {
		t.Fatalf("a reader posted: %v", err)
	}
	post, id, err := lf.AppendMessageIn(c, "news", "the news", 0, "", EventID{}, EventID{})
	if err != nil {
		t.Fatalf("the owner cannot post: %v", err)
	}
	ingest(t, lx, c, post)
	if _, _, err := lx.AppendReact(c, id, "👍", true); err != nil {
		t.Fatalf("a reader cannot react: %v", err)
	}
	if _, _, err := lx.AppendMessageIn(c, "news", "a comment", 0, "", EventID{}, id); err != nil {
		t.Fatalf("a reader cannot comment under a post: %v", err)
	}
	// a forged post of a reader is refused by everybody
	forged, _, err := lx.AppendKept(c, Draft{Kind: KindMsg, Ext: extFor("news"), Body: encodeBody(&MsgBody{Text: "forged"})})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := lf.Ingest(c, forged); err != ErrForbidden {
		t.Fatalf("a forged post was taken: %v", err)
	}

	// the type changes to an ordinary channel: the reader writes; and back
	raw, _, err = lf.AppendChannel(c, ChannelSpec{ID: "news", Name: "News"})
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, lx, c, raw)
	if ch, _ := lx.ChannelOf(c, "news"); ch.Broadcast || ch.ReadOnly {
		t.Fatalf("still a broadcast: %+v", ch)
	}
	if _, _, err := lx.AppendMessageIn(c, "news", "now a member writes", 0, "", EventID{}, EventID{}); err != nil {
		t.Fatalf("a member cannot write in an ordinary channel: %v", err)
	}
	raw, _, err = lf.AppendChannel(c, ChannelSpec{ID: "news", Name: "News", Broadcast: true})
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, lx, c, raw)
	if _, _, err := lx.AppendMessageIn(c, "news", "again no", 0, "", EventID{}, EventID{}); err != ErrForbidden {
		t.Fatalf("a reader posted after the change back: %v", err)
	}
}

// Only a text channel can be a broadcast: a voice room or a category with the flag is an ordinary one.
func TestBroadcastIsOnlyATextChannel(t *testing.T) {
	f := newAccount(t)
	c := Group("broadcast-kinds")
	lf := groupReplica(t, f, testRules{founder: f.id})
	member(t, lf, c, roster(f, "owner"))
	for _, s := range []ChannelSpec{{ID: "room", Name: "Room", Voice: true, Broadcast: true}, {ID: "cat", Name: "Cat", Category: true, Broadcast: true}} {
		if _, _, err := lf.AppendChannel(c, s); err != nil {
			t.Fatal(err)
		}
		if ch, _ := lf.ChannelOf(c, s.ID); ch.Broadcast || ch.ReadOnly {
			t.Fatalf("%s: %+v", s.ID, ch)
		}
	}
}

// A writer that sets the flag but not read_only (another build) still makes a read-only channel: the reader sets it too.
func TestBroadcastFlagAloneMakesTheChannelReadOnly(t *testing.T) {
	f, x := newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("broadcast-flag")
	lf, lx := groupReplica(t, f, rules), groupReplica(t, x, rules)
	ingest(t, lx, c, member(t, lf, c, roster(f, "owner", x, "member")))
	raw, _, err := lf.AppendKept(c, Draft{Kind: KindChannel, Body: encodeBody(&ChannelBody{Id: "feed", Name: "Feed", Broadcast: true})})
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, lx, c, raw)
	if ch, _ := lx.ChannelOf(c, "feed"); !ch.ReadOnly || !ch.Broadcast {
		t.Fatalf("%+v", ch)
	}
	if _, _, err := lx.AppendMessageIn(c, "feed", "hi", 0, "", EventID{}, EventID{}); err != ErrForbidden {
		t.Fatalf("a member posted: %v", err)
	}
}
