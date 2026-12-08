package convlog

import (
	"bytes"
	"errors"
	"testing"

	"google.golang.org/protobuf/proto"
)

func reachBody(n byte) []byte {
	return EncodeReachBody(bytes.Repeat([]byte{n}, 300), bytes.Repeat([]byte{n}, ReachSecretLen), bytes.Repeat([]byte{9}, 32), 2_000_000_000)
}

// reachGroup is a channel whose owner and one subscriber (who may not post) each keep a replica.
type reachGroup struct {
	c          Conv
	owner, sub account
	ownerLog   *Log
	subLog     *Log
	history    [][]byte
	rules      testRules
}

func newReachGroup(t *testing.T) *reachGroup {
	t.Helper()
	g := &reachGroup{c: Group("reach"), owner: newAccount(t), sub: newAccount(t)}
	g.rules = testRules{founder: g.owner.id, channel: true}
	g.ownerLog = groupReplica(t, g.owner, g.rules)
	g.subLog = groupReplica(t, g.sub, g.rules)
	if err := g.ownerLog.Open(g.c); err != nil {
		t.Fatal(err)
	}
	g.history = append(g.history, member(t, g.ownerLog, g.c, roster(g.owner, "owner", g.sub, "subscriber")))
	if err := g.subLog.Open(g.c); err != nil {
		t.Fatal(err)
	}
	ingestAll(g.subLog, g.c, g.history)
	return g
}

func ownerKey(a account) (k [32]byte) { copy(k[:], a.pub); return k }

// A member who may not write messages still writes its reach record, and the others keep it.
func TestReachIsTakenFromAMemberWhoMayNotWrite(t *testing.T) {
	g := newReachGroup(t)
	if _, _, err := g.subLog.AppendMessage(g.c, "нельзя", 0, "", EventID{}, EventID{}); err == nil {
		t.Fatal("the stand is wrong: a subscriber posts")
	}
	raw, _, err := g.subLog.AppendReach(g.c, reachBody(1))
	if err != nil {
		t.Fatalf("a subscriber writes its record: %v", err)
	}
	if _, _, err := g.ownerLog.Ingest(g.c, raw); err != nil {
		t.Fatalf("the owner takes it: %v", err)
	}
	r, ok := g.ownerLog.Reaches(g.c)[ownerKey(g.sub)]
	if !ok || r.Secret[0] != 1 || len(r.Relay) != 32 || r.NotAfter != 2_000_000_000 {
		t.Fatalf("the record: %v %+v", ok, r.NotAfter)
	}
}

// The latest record counts; the body of an older one (and its secret) does not stay.
func TestReachLatestReplacesTheOlderOne(t *testing.T) {
	g := newReachGroup(t)
	first, _, err := g.subLog.AppendReach(g.c, reachBody(1))
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := g.subLog.AppendReach(g.c, reachBody(2))
	if err != nil {
		t.Fatal(err)
	}
	// in any order
	for _, order := range [][][]byte{{first, second}, {second, first}} {
		l := groupReplica(t, g.owner, g.rules)
		if err := l.Open(g.c); err != nil {
			t.Fatal(err)
		}
		ingestAll(l, g.c, append(append([][]byte(nil), g.history...), order...))
		if r := l.Reaches(g.c)[ownerKey(g.sub)]; len(r.Secret) == 0 || r.Secret[0] != 2 {
			t.Fatalf("the latest record does not count: %v", r.Secret)
		}
		kept := 0
		for _, raw := range l.Export(g.c, 1<<20) {
			e, _, err := Decode(raw)
			if err != nil {
				t.Fatalf("a kept event does not verify: %v", err)
			}
			if e.Kind == KindReach && len(e.Body) > 0 {
				kept++
			}
		}
		if kept != 1 {
			t.Fatalf("%d bodies of reach records are kept, want the latest only", kept)
		}
	}
	// an empty body withdraws the record
	gone, _, err := g.subLog.AppendReach(g.c, nil)
	if err != nil {
		t.Fatalf("withdraw: %v", err)
	}
	l := groupReplica(t, g.owner, g.rules)
	_ = l.Open(g.c)
	ingestAll(l, g.c, append(append([][]byte(nil), g.history...), first, second, gone))
	if _, ok := l.Reaches(g.c)[ownerKey(g.sub)]; ok {
		t.Fatal("a withdrawn record is still there")
	}
}

func TestReachBodyBounds(t *testing.T) {
	g := newReachGroup(t)
	secret, relay := bytes.Repeat([]byte{1}, 16), bytes.Repeat([]byte{2}, 32)
	long, err := proto.Marshal(&ReachBody{Card: make([]byte, MaxReachCard+1), Secret: secret, Relay: relay, NotAfter: 1})
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string][]byte{
		"a long card":    long,
		"no card":        EncodeReachBody(nil, secret, relay, 1),
		"a short secret": EncodeReachBody([]byte{1}, secret[:8], relay, 1),
		"a short relay":  EncodeReachBody([]byte{1}, secret, relay[:31], 1),
		"no expiry":      EncodeReachBody([]byte{1}, secret, relay, 0),
		"not a body":     bytes.Repeat([]byte{0xff}, 40),
	} {
		if _, _, err := g.subLog.AppendReach(g.c, body); !errors.Is(err, ErrBadBody) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// only a group has them
	dm := DM(g.sub.id, g.owner.id)
	if _, _, err := g.subLog.AppendReach(dm, reachBody(1)); err == nil {
		t.Error("a direct chat took a reach record")
	}
}

// A file of the group (.fogzip) may have no password: it never carries a reach record, and an
// import takes none. The history a member hands a newcomer does carry them.
func TestReachNeverLeavesTheGroupInAFile(t *testing.T) {
	g := newReachGroup(t)
	raw, _, err := g.subLog.AppendReach(g.c, reachBody(7))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := g.ownerLog.Ingest(g.c, raw); err != nil {
		t.Fatal(err)
	}
	has := func(list [][]byte) bool {
		for _, r := range list {
			if e, _, err := Decode(r); err == nil && e.Kind == KindReach {
				return true
			}
		}
		return false
	}
	if !has(g.ownerLog.Export(g.c, 1<<20)) {
		t.Fatal("a newcomer gets no reach records")
	}
	if has(g.ownerLog.ExportFile(g.c, 1<<20)) {
		t.Fatal("a file of the group carries a reach record")
	}
	other := groupReplica(t, g.owner, g.rules)
	_ = other.Open(g.c)
	other.ImportHistory(g.c, append(append([][]byte(nil), g.history...), raw))
	if len(other.Reaches(g.c)) != 0 || has(other.Export(g.c, 1<<20)) {
		t.Fatal("an import took a reach record")
	}
}

// A stripped copy of the latest record, passed on by somebody else, does not take its place for
// good: the full copy that comes later counts (review F2).
func TestReachStrippedCopyFirstDoesNotHideTheRecord(t *testing.T) {
	g := newReachGroup(t)
	full, _, err := g.subLog.AppendReach(g.c, reachBody(5))
	if err != nil {
		t.Fatal(err)
	}
	e, _, err := Decode(full)
	if err != nil {
		t.Fatal(err)
	}
	stripped, err := Encode(Strip(e))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := g.ownerLog.Ingest(g.c, stripped); err != nil {
		t.Fatalf("the stripped copy: %v", err)
	}
	if _, _, err := g.ownerLog.Ingest(g.c, full); err != nil {
		t.Fatalf("the full copy: %v", err)
	}
	if r := g.ownerLog.Reaches(g.c)[ownerKey(g.sub)]; len(r.Secret) == 0 || r.Secret[0] != 5 {
		t.Fatalf("the record hidden by a stripped copy: %v", r.Secret)
	}
	found := false
	for _, raw := range g.ownerLog.Export(g.c, 1<<20) {
		found = found || bytes.Equal(raw, full)
	}
	if !found {
		t.Fatal("the full copy is not kept for the others")
	}
}

// Past the bound of reach events of one author the next ones are still taken into the vector, so
// that the rest of what the author writes still syncs; they count no more (review F8).
func TestReachBoundDoesNotStallSync(t *testing.T) {
	g := newReachGroup(t)
	var last []byte
	for i := 0; i <= MaxReachPerAuthor; i++ {
		raw, _, err := g.subLog.AppendReach(g.c, reachBody(byte(i%250+1)))
		if err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
		if _, _, err := g.ownerLog.Ingest(g.c, raw); err != nil {
			t.Fatalf("ingest %d: %v", i, err)
		}
		last = raw
	}
	e, _, _ := Decode(last)
	m, ok := g.ownerLog.Meta(g.c)
	if !ok || m.VV[peerHex(AuthorID(e))] != e.Seq {
		t.Fatalf("the vector stopped at %d of %d", m.VV[peerHex(AuthorID(e))], e.Seq)
	}
}

// An older build sees a kind it does not know: it keeps and forwards it from a member who may
// write, and does not break.
func TestReachAsAnUnknownKindOfAnOlderBuild(t *testing.T) {
	g := newReachGroup(t)
	const later uint32 = 200 // what kind 14 is to a build before it
	raw, _, err := g.ownerLog.AppendKept(g.c, Draft{Kind: later, Body: reachBody(3)})
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	if _, fresh, err := g.subLog.Ingest(g.c, raw); err != nil || !fresh {
		t.Fatalf("an older build refuses it: %v", err)
	}
	found := false
	for _, r := range g.subLog.Export(g.c, 1<<20) {
		found = found || bytes.Equal(r, raw)
	}
	if !found {
		t.Fatal("it is not forwarded as it came")
	}
}

// A reach record belongs to the log of a space: a direct conversation takes none, so nobody can
// make a way known by writing to a person (review B3).
func TestReachIsOfAGroupLogOnly(t *testing.T) {
	a, b := newAccount(t), newAccount(t)
	l := replica(t, a)
	dm := DM(a.id, b.id)
	if err := l.Open(dm); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.AppendReach(dm, reachBody(1)); err == nil {
		t.Fatal("a direct conversation took a reach record")
	}
	// the same event written past AppendReach: what applies an event refuses it too
	if _, _, err := l.Append(dm, Draft{Kind: KindReach, Body: reachBody(2)}); err == nil {
		t.Fatal("a direct conversation applied a reach record")
	}
	if n := len(l.Reaches(dm)); n != 0 {
		t.Fatalf("%d reach records in a direct conversation", n)
	}
}
