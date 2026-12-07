package convlog

// 1112: the arrival of a message something waited for costs what waited for it, not the size of the
// conversation nor of everything else that waits.

import (
	"encoding/binary"
	"testing"
	"time"
)

func TestTheArrivalOfATargetCostsLittle(t *testing.T) {
	if testing.Short() {
		t.Skip("writes some thousands of events")
	}
	w := newAuthz(t)
	l := w.receiver()
	take := func(raw []byte) {
		if _, _, err := l.Ingest(w.c, raw); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 3000; i++ {
		raw, _ := say(t, w.ly, w.c, "history")
		take(raw)
	}
	react := func(from *Log, target EventID) []byte {
		raw, _, err := from.AppendKept(w.c, Draft{Kind: KindReact, Target: target, Body: encodeBody(&ReactBody{Emoji: "+", On: true})})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	for i := 1; i <= MaxWaitingPerAuthor; i++ {
		var nothing EventID
		binary.BigEndian.PutUint32(nothing[:], uint32(i))
		take(react(w.lx, nothing))
	}
	rebuilt := false
	l.OnChange(func(ch Change) { rebuilt = rebuilt || ch.Rebuilt })
	best := time.Hour
	for i := 0; i < 5; i++ { // the best of five: the machine is shared
		raw, id := say(t, w.ly, w.c, "overtaken")
		take(react(w.la, id))
		start := time.Now()
		take(raw)
		best = min(best, time.Since(start))
		if m, ok := l.Message(w.c, id); !ok || len(m.Reactions) != 1 {
			t.Fatalf("what waited is not there: %v %+v", ok, m.Reactions)
		}
	}
	t.Logf("arrival of a target: %v", best)
	if rebuilt || best > 5*time.Millisecond {
		t.Fatalf("rebuilt %v, %v", rebuilt, best)
	}
}
