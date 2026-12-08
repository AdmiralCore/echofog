package convlog

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"

	"google.golang.org/protobuf/proto"
)

const lookJSON = `{"v":1,"name":"Ночь","look":{"theme":"night"}}`

func (g *metaGroup) look(i int, preset, fid []byte) []byte {
	g.t.Helper()
	raw, _, err := g.logs[i].AppendGroupLook(g.c, preset, fid)
	if err != nil {
		g.t.Fatalf("replica %d publishes a look: %v", i, err)
	}
	g.spread(raw)
	return raw
}

func (g *metaGroup) forgeLook(i int, preset []byte) []byte {
	g.t.Helper()
	body, err := proto.Marshal(&GroupLookBody{Preset: preset})
	if err != nil {
		g.t.Fatal(err)
	}
	raw, _, err := g.logs[i].AppendKept(g.c, Draft{Kind: KindGroupLook, Body: body})
	if err != nil || raw == nil {
		g.t.Fatalf("the stand cannot write the record of replica %d: %v", i, err)
	}
	g.spread(raw)
	return raw
}

// wantLook checks the preset at every replica; nil means that there is no look.
func (g *metaGroup) wantLook(preset []byte, when string) {
	g.t.Helper()
	for i, l := range g.logs {
		m, ok := l.GroupLook(g.c)
		switch {
		case preset == nil && ok:
			g.t.Errorf("%s: replica %d has a look %q, want none", when, i, m.Preset)
		case preset != nil && (!ok || !bytes.Equal(m.Preset, preset)):
			g.t.Errorf("%s: replica %d has %v %q, want %q", when, i, ok, m.Preset, preset)
		}
	}
}

func TestGroupLookOfTheOwnerReachesEveryReplica(t *testing.T) {
	g := newMetaGroup(t, "member", "member")
	g.wantLook(nil, "a new group")
	g.look(0, []byte(lookJSON), nil)
	g.wantLook([]byte(lookJSON), "after the owner published")
	fid := bytes.Repeat([]byte{7}, 16)
	g.look(0, []byte(`{"v":1}`), fid)
	g.wantLook([]byte(`{"v":1}`), "the record is the whole value")
	if m, _ := g.logs[2].GroupLook(g.c); m.Fid != "07070707070707070707070707070707" {
		t.Errorf("the file of the look: %q", m.Fid)
	}
	g.look(0, nil, nil)
	g.wantLook(nil, "an empty preset takes the look away")
}

func TestGroupLookTakesTheRightToManageTheGroup(t *testing.T) {
	g := newMetaGroup(t, "admin", "member")
	for i := 1; i <= 2; i++ {
		if _, _, err := g.logs[i].AppendGroupLook(g.c, []byte(lookJSON), nil); !errors.Is(err, ErrForbidden) {
			t.Errorf("replica %d without the right: %v, want ErrForbidden", i, err)
		}
	}
	g.forgeLook(1, []byte(`{"v":1,"name":"админ"}`))
	g.forgeLook(2, []byte(`{"v":1,"name":"участник"}`))
	g.wantLook(nil, "records of members without the right")
	g.look(0, []byte(lookJSON), nil)
	g.forgeLook(2, []byte(`{"v":1,"name":"после"}`))
	g.wantLook([]byte(lookJSON), "a later record without the right")
}

func TestGroupLookLastInTheOrderOfTheLogWins(t *testing.T) {
	g := newMetaGroup(t, "member")
	first, _, err := g.logs[0].AppendGroupLook(g.c, []byte(`{"v":1,"name":"первое"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := g.logs[0].AppendGroupLook(g.c, []byte(`{"v":1,"name":"второе"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	ingestAll(g.logs[1], g.c, [][]byte{second, first})
	g.wantLook([]byte(`{"v":1,"name":"второе"}`), "delivered in reverse order")
	ingestAll(g.logs[0], g.c, [][]byte{first, second})
	g.wantLook([]byte(`{"v":1,"name":"второе"}`), "delivered in order")
}

func TestGroupLookLimits(t *testing.T) {
	g := newMetaGroup(t)
	big := bytes.Repeat([]byte{'a'}, MaxGroupLookJSON+1)
	if _, _, err := g.logs[0].AppendGroupLook(g.c, big, nil); !errors.Is(err, ErrBadBody) {
		t.Errorf("a preset over the limit: %v, want ErrBadBody", err)
	}
	if _, _, err := g.logs[0].AppendGroupLook(g.c, []byte(lookJSON), []byte{1, 2, 3}); !errors.Is(err, ErrBadBody) {
		t.Errorf("a file id of 3 bytes: %v, want ErrBadBody", err)
	}
	g.look(0, bytes.Repeat([]byte{'a'}, MaxGroupLookJSON), nil)
	g.wantLook(bytes.Repeat([]byte{'a'}, MaxGroupLookJSON), "a preset at the limit")
	// the receiver judges the limits again
	g.forgeLook(0, big)
	g.wantLook(bytes.Repeat([]byte{'a'}, MaxGroupLookJSON), "a record over the limit has no effect")
}

func TestGroupLookOnlyInAGroup(t *testing.T) {
	a, b := newAccount(t), newAccount(t)
	l := replica(t, a)
	c := DM(a.id, b.id)
	if err := l.Open(c); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.AppendGroupLook(c, []byte(lookJSON), nil); err == nil {
		t.Error("a direct chat takes a group look record")
	}
}

func TestGroupLookSurvivesARebuild(t *testing.T) {
	g := newMetaGroup(t, "member")
	g.look(0, []byte(lookJSON), nil)
	for _, l := range g.logs {
		l.mu.Lock()
		_, err := l.rebuildLocked(g.c, l.bc(g.c.ID))
		l.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	}
	g.wantLook([]byte(lookJSON), "after a rebuild")
}

func TestGroupLookIsDroppedWithTheGroup(t *testing.T) {
	g := newMetaGroup(t)
	g.look(0, []byte(lookJSON), nil)
	if err := g.logs[0].Drop(g.c); err != nil {
		t.Fatal(err)
	}
	if _, ok := g.logs[0].GroupLook(g.c); ok {
		t.Error("the look outlived the group")
	}
}

// A copy of a record without its body is never taken: the sync asks for the record again.
func TestGroupLookAStrippedCopyDoesNotStopTheSync(t *testing.T) {
	g := newMetaGroup(t, "member")
	raw, _, err := g.logs[0].AppendGroupLook(g.c, []byte(lookJSON), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, kept, _ := g.logs[1].Ingest(g.c, strippedCopy(t, raw)); kept {
		t.Error("the copy without a body was taken")
	}
	ingestAll(g.logs[1], g.c, [][]byte{raw})
	if m, ok := g.logs[1].GroupLook(g.c); !ok || !bytes.Equal(m.Preset, []byte(lookJSON)) {
		t.Errorf("the full copy after the stripped one: %v %q", ok, m.Preset)
	}
}

func TestGroupLookKindIsKnown(t *testing.T) {
	if !KnownKind(KindGroupLook) {
		t.Error("this build does not know the kind of the look")
	}
}

// The bytes of a body are the reference of docs/protocol/v2/group-look.md §6: two fields, the preset and the
// file id, in the order of their numbers.
func TestGroupLookBodyReferenceBytes(t *testing.T) {
	const want = "0a077b2276223a317d1210" + "07070707070707070707070707070707"
	got, err := proto.Marshal(&GroupLookBody{Preset: []byte(`{"v":1}`), Fid: bytes.Repeat([]byte{7}, 16)})
	if err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(got) != want {
		t.Errorf("body %x, want %s", got, want)
	}
	var back GroupLookBody
	if err := proto.Unmarshal(mustHex(t, want), &back); err != nil || string(back.Preset) != `{"v":1}` || len(back.Fid) != 16 {
		t.Errorf("the reference bytes do not read back: %v %+v", err, &back)
	}
	// no file: the second field is absent
	got, _ = proto.Marshal(&GroupLookBody{Preset: []byte(`{"v":1}`)})
	if hex.EncodeToString(got) != "0a077b2276223a317d" {
		t.Errorf("body without a file %x", got)
	}
}
