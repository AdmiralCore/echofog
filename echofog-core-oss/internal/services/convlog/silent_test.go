package convlog

import (
	"bytes"
	"encoding/hex"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

// The media of a group's look travels as a message with an attachment that carries the service mark: it counts
// nowhere. Only an author who may publish the look can make a message silent.

func silentAtt(b byte) *Attachment {
	a := goodAtt()
	a.Fid = bytes.Repeat([]byte{b}, 16)
	a.Name = "фон.png"
	a.Mime = "image/png"
	return a
}

// post writes a message of the replica i with the body, whatever its rights (what a changed build sends).
func (g *metaGroup) forgeMsg(i int, b *MsgBody) []byte {
	g.t.Helper()
	raw, _, err := g.logs[i].AppendKept(g.c, Draft{Kind: KindMsg, Body: encodeBody(b)})
	if err != nil || raw == nil {
		g.t.Fatalf("the stand cannot write the message of replica %d: %v", i, err)
	}
	g.spread(raw)
	return raw
}

// text writes an ordinary message as replica i.
func (g *metaGroup) text(i int, s string) EventID {
	g.t.Helper()
	raw, id, err := g.logs[i].Append(g.c, Draft{Kind: KindMsg, Body: encodeBody(&MsgBody{Text: s})})
	if err != nil {
		g.t.Fatal(err)
	}
	g.spread(raw)
	return id
}

func (g *metaGroup) silent(i int, a *Attachment) []byte {
	g.t.Helper()
	raw, _, err := g.logs[i].AppendSilentAttachment(g.c, "", a, a.Name)
	if err != nil {
		g.t.Fatalf("replica %d writes the media message: %v", i, err)
	}
	g.spread(raw)
	return raw
}

func (g *metaGroup) metaOf(i int) Meta {
	g.t.Helper()
	m, _ := g.logs[i].Meta(g.c)
	return m
}

func TestSilentAttachmentCountsNowhere(t *testing.T) {
	g := newMetaGroup(t, "member", "member")
	last := g.text(0, "последнее настоящее")
	before := g.metaOf(1)
	if before.Unread != 1 || before.LastID != last.String() {
		t.Fatalf("the stand: unread %d, last %s", before.Unread, before.LastID)
	}
	a := silentAtt(0x31)
	g.silent(0, a)
	for i := 1; i <= 2; i++ {
		m := g.metaOf(i)
		if m.LastID != before.LastID || m.LastTS != before.LastTS || m.LastLamport != before.LastLamport {
			t.Errorf("replica %d: the last message moved to %s (was %s)", i, m.LastID, before.LastID)
		}
		if m.Unread != before.Unread || m.Mentions != before.Mentions {
			t.Errorf("replica %d: unread %d, want %d", i, m.Unread, before.Unread)
		}
		ref, ok := g.logs[i].AttachmentIn(g.c, fidOf(a))
		if !ok {
			t.Fatalf("replica %d: the file is not found by its id: the files of the group would not serve it", i)
		}
		if !ref.Msg.Silent || ref.Msg.Kind != "file" {
			t.Errorf("replica %d: the message %+v is not marked as a service message", i, ref.Msg)
		}
	}
	// an ordinary attachment of the same author counts as any message
	g.spread(mustAppendAtt(t, g.logs[0], g.c, silentAtt(0x32)))
	m := g.metaOf(1)
	if m.Unread != before.Unread+1 || m.LastID == before.LastID {
		t.Errorf("an ordinary attachment: unread %d, last %s", m.Unread, m.LastID)
	}
}

func mustAppendAtt(t *testing.T, l *Log, c Conv, a *Attachment) []byte {
	t.Helper()
	raw, _, err := l.AppendAttachment(c, "", a, a.Name, EventID{}, EventID{})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Nobody else can hide a message by marking it: the mark of an author without the right is ignored.
func TestSilentMarkOfAMemberWithoutTheRightIsIgnored(t *testing.T) {
	g := newMetaGroup(t, "admin", "member", "member")
	g.text(0, "первое")
	for i, name := range []string{"admin", "member"} {
		before := g.metaOf(3)
		a := silentAtt(byte(0x40 + i))
		raw := g.forgeMsg(i+1, &MsgBody{Text: a.Name, Att: a, Silent: true})
		m := g.metaOf(3)
		if m.Unread != before.Unread+1 {
			t.Errorf("%s: unread %d, want %d: the message was hidden", name, m.Unread, before.Unread+1)
		}
		if m.LastID == before.LastID {
			t.Errorf("%s: the last message did not move", name)
		}
		ref, ok := g.logs[3].AttachmentIn(g.c, fidOf(a))
		if !ok || ref.Msg.Silent {
			t.Errorf("%s: found %v, silent %v: the message must be an ordinary one", name, ok, ref.Msg.Silent)
		}
		_ = raw
	}
}

// The mark means something on an attachment only.
func TestSilentMarkWithoutAFileIsIgnored(t *testing.T) {
	g := newMetaGroup(t, "member")
	before := g.metaOf(1)
	g.forgeMsg(0, &MsgBody{Text: "тихий текст", Silent: true})
	if m := g.metaOf(1); m.Unread != before.Unread+1 || m.LastID == before.LastID {
		t.Errorf("a text with the mark: unread %d, last %s", m.Unread, m.LastID)
	}
}

// What the log computes again (a rebuild, the read point moving) does not count the service message either.
func TestSilentAttachmentIsNotCountedAfterARebuildOrMarkRead(t *testing.T) {
	g := newMetaGroup(t, "member")
	first := g.text(0, "первое")
	g.silent(0, silentAtt(0x51))
	second := g.text(0, "второе")
	g.silent(0, silentAtt(0x52))
	l := g.logs[1]
	if m := g.metaOf(1); m.Unread != 2 {
		t.Fatalf("unread %d, want 2 (the two ordinary messages)", m.Unread)
	}
	l.mu.Lock()
	_, err := l.rebuildLocked(g.c, l.bc(g.c.ID))
	l.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if m := g.metaOf(1); m.Unread != 2 || m.LastID != second.String() {
		t.Errorf("after a rebuild: unread %d, last %s", m.Unread, m.LastID)
	}
	if err := l.MarkRead(g.c, first); err != nil {
		t.Fatal(err)
	}
	if m := g.metaOf(1); m.Unread != 1 {
		t.Errorf("after the first was read: unread %d, want 1", m.Unread)
	}
	if err := l.MarkRead(g.c, second); err != nil {
		t.Fatal(err)
	}
	if m := g.metaOf(1); m.Unread != 0 {
		t.Errorf("after the second was read: unread %d, want 0", m.Unread)
	}
}

// The reference bytes of docs/protocol/v2/group-look.md §5: the body of the message that carries the media.
func TestSilentBodyReferenceBytes(t *testing.T) {
	a := &Attachment{Fid: bytes.Repeat([]byte{7}, 16), Size: 1, MerkleRoot: bytes.Repeat([]byte{9}, 32), Name: "a.png", Mime: "image/png"}
	body, err := proto.Marshal(&MsgBody{Text: "a.png", Att: a, Silent: true})
	if err != nil {
		t.Fatal(err)
	}
	const want = "0a05612e706e67" + // text = "a.png"
		"3248" + "0a10" + "07070707070707070707070707070707" + "1001" + "1a20" +
		"0909090909090909090909090909090909090909090909090909090909090909" + "2205612e706e67" + "2a09696d6167652f706e67" + // att
		"3801" // silent = true (field 7, varint)
	if hex.EncodeToString(body) != want {
		t.Errorf("body %x, want %s", body, want)
	}
	// field 7 is a varint 1 at the end: an older reader skips it
	if !bytes.HasSuffix(body, protowire.AppendVarint(protowire.AppendTag(nil, 7, protowire.VarintType), 1)) {
		t.Error("the mark is not the field 7 varint")
	}
}

// The same in a channel of the group: its last message, its unread count (also after a rebuild and a read mark).
func TestSilentAttachmentInAChannelCountsNowhere(t *testing.T) {
	g := newMetaGroup(t, "member")
	raw, _, err := g.logs[0].AppendChannel(g.c, ChannelSpec{ID: "dev", Name: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	g.spread(raw)
	say := func(text string) EventID {
		raw, id, err := g.logs[0].Append(g.c, Draft{Kind: KindMsg, Ext: extFor("dev"), Body: encodeBody(&MsgBody{Text: text})})
		if err != nil {
			t.Fatal(err)
		}
		g.spread(raw)
		return id
	}
	first := say("раз")
	a := silentAtt(0x61)
	raw, _, err = g.logs[0].AppendSilentAttachment(g.c, "dev", a, a.Name)
	if err != nil {
		t.Fatal(err)
	}
	g.spread(raw)
	second := say("два")
	a = silentAtt(0x62)
	raw, _, err = g.logs[0].AppendSilentAttachment(g.c, "dev", a, a.Name)
	if err != nil {
		t.Fatal(err)
	}
	g.spread(raw)
	stat := func() *ChanStat {
		m := g.metaOf(1)
		st := m.Chans["dev"]
		if st == nil {
			t.Fatal("no stats of the channel")
		}
		return st
	}
	if st := stat(); st.Unread != 2 || st.LastID != second.String() {
		t.Fatalf("unread %d, last %s (want 2, %s)", st.Unread, st.LastID, second)
	}
	l := g.logs[1]
	l.mu.Lock()
	_, err = l.rebuildLocked(g.c, l.bc(g.c.ID))
	l.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if st := stat(); st.Unread != 2 || st.LastID != second.String() {
		t.Errorf("after a rebuild: unread %d, last %s", st.Unread, st.LastID)
	}
	if err := l.MarkReadIn(g.c, "dev", first); err != nil {
		t.Fatal(err)
	}
	if st := stat(); st.Unread != 1 {
		t.Errorf("after the first was read: unread %d, want 1", st.Unread)
	}
}
