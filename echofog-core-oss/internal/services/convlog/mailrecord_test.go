package convlog

import "testing"

// A member without a way publishes the mail part of a record alone (reach-card.md 7.5).
func TestARecordOfMailAloneIsTakenOnlyWhole(t *testing.T) {
	g := newReachGroup(t)
	only := func(e ReachExt) []byte { return EncodeReachBodyExt(nil, nil, nil, 2_000_000_000, e) }
	raw, _, err := g.subLog.AppendReach(g.c, only(goodExt()))
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, g.ownerLog, g.c, raw)
	r, ok := g.ownerLog.Reaches(g.c)[ownerKey(g.sub)]
	if !ok || len(r.Card) != 0 || len(r.Anchors) != 2 || r.Queue == nil || len(r.SealKey) != SealKeyLen {
		t.Fatalf("%v %+v", ok, r)
	}
	for name, spoil := range map[string]func(e *ReachExt){
		"no anchors":     func(e *ReachExt) { e.Anchors, e.Queue = nil, nil },
		"no queue":       func(e *ReachExt) { e.Queue = nil },
		"no sealing key": func(e *ReachExt) { e.SealKey = nil },
		"nothing at all": func(e *ReachExt) { *e = ReachExt{} },
	} {
		e := goodExt()
		spoil(&e)
		if _, err := checkReachBody(only(e)); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	// a card without a secret stays refused, whatever the mail part says
	if _, err := checkReachBody(EncodeReachBodyExt([]byte{1}, nil, nil, 2_000_000_000, goodExt())); err == nil {
		t.Error("half of a way: taken")
	}
	// an empty body still withdraws the record
	gone, _, err := g.subLog.AppendReach(g.c, nil)
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, g.ownerLog, g.c, gone)
	if _, ok := g.ownerLog.Reaches(g.c)[ownerKey(g.sub)]; ok {
		t.Fatal("the withdrawn record is still there")
	}
}
