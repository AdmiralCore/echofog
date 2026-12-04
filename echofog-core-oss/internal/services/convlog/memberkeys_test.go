package convlog

import (
	"bytes"
	"testing"

	"google.golang.org/protobuf/proto"
)

func goodExt() ReachExt {
	n := bytes.Repeat([]byte{1}, 32)
	return ReachExt{
		Anchors: []*ReachAnchor{{Node: n, Hs: bytes.Repeat([]byte{2}, 32)}, {Node: bytes.Repeat([]byte{3}, 32), Hs: bytes.Repeat([]byte{4}, 32)}},
		Queue:   &ReachQueue{Anchor: n, Queue: bytes.Repeat([]byte{5}, 16), NotAfter: 2_000_000_000},
		SealKey: bytes.Repeat([]byte{6}, SealKeyLen),
	}
}

func extBody(card int, e ReachExt) []byte {
	return EncodeReachBodyExt(bytes.Repeat([]byte{7}, card), bytes.Repeat([]byte{8}, ReachSecretLen), bytes.Repeat([]byte{9}, 32), 2_000_000_000, e)
}

func TestReachMailPart(t *testing.T) {
	g := newReachGroup(t)
	raw, _, err := g.subLog.AppendReach(g.c, extBody(300, goodExt()))
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, g.ownerLog, g.c, raw)
	r, ok := g.ownerLog.Reaches(g.c)[ownerKey(g.sub)]
	if !ok || len(r.Anchors) != 2 || r.Anchors[1].Node[0] != 3 || r.Anchors[1].HS[0] != 4 || r.Queue == nil || r.Queue.Queue[0] != 5 ||
		r.Queue.NotAfter != 2_000_000_000 || len(r.SealKey) != SealKeyLen {
		t.Fatalf("%v %+v", ok, r)
	}
	// a record of before reads as it did
	old, err := checkReachBody(reachBody(1))
	if err != nil || len(old.Anchors) != 0 || old.SpaceQueue != nil || old.SealKey != nil {
		t.Fatalf("old record: %v %v", old, err)
	}
}

func TestReachMailPartLimits(t *testing.T) {
	size := func(n int) []byte {
		b := extBody(n, goodExt())
		return b
	}
	card := 700
	card += MaxReachBody - len(size(card))
	if card > MaxReachCard || len(size(card)) != MaxReachBody {
		t.Fatalf("the stand is wrong: card %d, body %d", card, len(size(card)))
	}
	if _, err := checkReachBody(size(card)); err != nil {
		t.Fatalf("a body of %d bytes: %v", MaxReachBody, err)
	}
	if MaxReachBody != 1152 {
		t.Fatalf("MaxReachBody %d", MaxReachBody)
	}
	if _, err := checkReachBody(size(card + 1)); err == nil {
		t.Fatalf("a body of %d bytes", MaxReachBody+1)
	}
	bad := map[string]func(e *ReachExt){
		"three anchors": func(e *ReachExt) {
			e.Anchors = append(e.Anchors, &ReachAnchor{Node: bytes.Repeat([]byte{11}, 32), Hs: bytes.Repeat([]byte{1}, 32)})
		},
		"short node":            func(e *ReachExt) { e.Anchors[1].Node = e.Anchors[1].Node[:31] },
		"short handshake key":   func(e *ReachExt) { e.Anchors[1].Hs = e.Anchors[1].Hs[:31] },
		"the same anchor twice": func(e *ReachExt) { e.Anchors[1].Node = e.Anchors[0].Node },
		"queue on another node": func(e *ReachExt) { e.Queue.Anchor = bytes.Repeat([]byte{12}, 32) },
		"queue without anchors": func(e *ReachExt) { e.Anchors = nil },
		"short queue":           func(e *ReachExt) { e.Queue.Queue = e.Queue.Queue[:15] },
		"queue without an end":  func(e *ReachExt) { e.Queue.NotAfter = 0 },
		"short sealing key":     func(e *ReachExt) { e.SealKey = e.SealKey[:31] },
		"long sealing key":      func(e *ReachExt) { e.SealKey = append(e.SealKey, 0) },
	}
	for name, f := range bad {
		e := goodExt()
		f(&e)
		if _, err := checkReachBody(extBody(300, e)); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}

func kemOf(n byte) []byte { return EncodeMemberKeysBody(bytes.Repeat([]byte{n}, MemberKEMLen)) }

// Every member writes its keys, the latest record counts, and an older build keeps the event.
func TestMemberKeys(t *testing.T) {
	g := newReachGroup(t)
	first, _, err := g.subLog.AppendMemberKeys(g.c, kemOf(1))
	if err != nil {
		t.Fatalf("a subscriber writes its keys: %v", err)
	}
	second, _, err := g.subLog.AppendMemberKeys(g.c, kemOf(2))
	if err != nil {
		t.Fatal(err)
	}
	for _, order := range [][][]byte{{first, second}, {second, first}} {
		l := groupReplica(t, g.owner, g.rules)
		if err := l.Open(g.c); err != nil {
			t.Fatal(err)
		}
		ingestAll(l, g.c, append(append([][]byte(nil), g.history...), order...))
		k := l.MemberKEMKeys(g.c)[ownerKey(g.sub)]
		if len(k) != MemberKEMLen || k[0] != 2 {
			t.Fatalf("%d bytes", len(k))
		}
		l.mu.Lock()
		_, err := l.rebuildLocked(g.c, l.bc(g.c.ID))
		l.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		if k = l.MemberKEMKeys(g.c)[ownerKey(g.sub)]; len(k) != MemberKEMLen || k[0] != 2 {
			t.Fatalf("after a rebuild: %d bytes", len(k))
		}
	}
	// a changed event is refused: the keys are signed by their author
	bad := bytes.Clone(second)
	bad[len(bad)-1] ^= 1
	if _, _, err := g.ownerLog.Ingest(g.c, bad); err == nil {
		t.Fatal("a changed event was taken")
	}
	gone, _, err := g.subLog.AppendMemberKeys(g.c, nil)
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, g.ownerLog, g.c, first, second, gone)
	if k := g.ownerLog.MemberKEMKeys(g.c); len(k) != 0 {
		t.Fatalf("withdrawn keys stay: %d", len(k))
	}
}

// A group that was left or deleted leaves no member keys behind.
func TestDropForgetsMemberKeys(t *testing.T) {
	g := newReachGroup(t)
	raw, _, err := g.subLog.AppendMemberKeys(g.c, kemOf(1))
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, g.ownerLog, g.c, raw)
	if n := len(g.ownerLog.MemberKEMKeys(g.c)); n != 1 {
		t.Fatalf("the stand is wrong: %d keys", n)
	}
	if err := g.ownerLog.Drop(g.c); err != nil {
		t.Fatal(err)
	}
	if n := len(g.ownerLog.MemberKEMKeys(g.c)); n != 0 {
		t.Fatalf("%d keys stay after the group was dropped", n)
	}
}

func TestMemberKeysLimits(t *testing.T) {
	g := newReachGroup(t)
	for _, n := range []int{1, MemberKEMLen - 1, MemberKEMLen + 1} {
		body, err := proto.Marshal(&MemberKeysBody{Kem: make([]byte, n)})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := g.subLog.AppendMemberKeys(g.c, body); err == nil {
			t.Errorf("a key of %d bytes was taken", n)
		}
	}
}
