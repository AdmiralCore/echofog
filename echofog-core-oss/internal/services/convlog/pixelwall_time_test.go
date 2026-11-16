package convlog

import (
	"math/rand"
	"reflect"
	"testing"
)

// ---- MSG-FUN-2, return 1: the time model and the mutations of the rules ----------------------------------------------
//
// M1: a signer's ts_ms is a claim. The wall must not give more than one pixel per interval to a signer who lies
// about it, and must give every replica the same wall whatever the order and the time the records came in.
// M2: each rule of pixelwall.md §4 has a test that goes red when the rule is changed.

func countedBy(l *Log, c Conv, a account) int {
	fr, _ := l.PixelFrames(c, 0, 1<<20)
	n := 0
	for _, f := range fr {
		if f.Author == a.id.String() {
			n++
		}
	}
	return n
}

// a wall in the live state: the owner's settings, two honest members who place a pixel now, and a signer who lies
func probeSet(t *testing.T, w *wallWorld) [][]byte {
	t.Helper()
	c := w.c
	evs := [][]byte{pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60))}
	// the lie: twelve pixels dated from four minutes ago to seven minutes ahead, a minute apart, in a row of seq and lamport
	for i := 0; i < 12; i++ {
		ts := t0 - 4*60*1000 + int64(i)*60*1000
		evs = append(evs, pixEvent(t, w.x, c, uint64(i+1), uint64(20+i), ts, pixSet(uint32(i), 0, uint32(i))))
	}
	// the honest ones, who write after they have seen the lie, with the clock of the moment
	evs = append(evs, pixEvent(t, w.y, c, 1, 40, t0+5000, pixSet(3, 3, 3)))
	evs = append(evs, pixEvent(t, w.z, c, 1, 41, t0+6000, pixSet(4, 4, 4)))
	return evs
}

func TestAModifiedClientDatingTenPixelsInAMinuteWindowIsCountedAtMostOnce(t *testing.T) {
	w := newWall(t)
	r := w.reader(t)
	for _, e := range probeSet(t, w) {
		_, _, _ = r.Ingest(w.c, e)
	}
	if got := countedBy(r, w.c, w.x); got > 1 {
		t.Fatalf("a client that dated 12 pixels from -4 to +7 minutes, a minute apart, has %d counted (interval 60 s)", got)
	}
	if countedBy(r, w.c, w.y) != 1 || countedBy(r, w.c, w.z) != 1 {
		t.Fatalf("the honest members were not counted: y %d, z %d", countedBy(r, w.c, w.y), countedBy(r, w.c, w.z))
	}
}

func TestTheWallOfALiarIsTheSameInAnyOrderAndAtAnyTime(t *testing.T) {
	w := newWall(t)
	evs := probeSet(t, w)
	ref := w.reader(t)
	for _, e := range evs {
		_, _, _ = ref.Ingest(w.c, e)
	}
	want := viewOf(ref, w.c)
	for round := 0; round < 40; round++ {
		order := append([][]byte(nil), evs...)
		rand.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
		r := w.reader(t)
		// the replica's clock is anywhere: the time the records come in decides nothing
		*w.clk = t0 + int64(rand.Intn(1<<30)) - (1 << 29)
		if round%2 == 0 {
			ingestAll(r, w.c, order)
		} else {
			r.ImportHistory(w.c, order)
		}
		r.RebuildIfNeeded(w.c)
		if got := viewOf(r, w.c); !reflect.DeepEqual(got, want) {
			t.Fatalf("round %d: another wall\n got %+v\nwant %+v", round, got.Wall, want.Wall)
		}
	}
	*w.clk = t0 + 5000
}

// a replica that holds the same records by a sync later has the same wall as one that took them live
func TestAPixelIsJudgedTheSameLiveAndByHistory(t *testing.T) {
	w := newWall(t)
	c := w.c
	ev := [][]byte{
		pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)),
		pixEvent(t, w.x, c, 1, 20, t0+20*60*1000, pixSet(1, 1, 1)), // twenty minutes ahead of any clock of this test
		pixEvent(t, w.y, c, 1, 21, t0-30*60*1000, pixSet(2, 2, 2)), // thirty minutes behind
	}
	live, hist := w.reader(t), w.reader(t)
	for _, e := range ev {
		_, _, _ = live.Ingest(c, e)
	}
	hist.ImportHistory(c, ev)
	if a, b := viewOf(live, c), viewOf(hist, c); !reflect.DeepEqual(a, b) {
		t.Fatalf("live and history differ:\n live %+v\n hist %+v", a.Wall, b.Wall)
	}
}

// ---- M2: the rules of §4, each held by a test -----------------------------------------------------------------------

func newWall16(t *testing.T) (*wallWorld, *Log) {
	t.Helper()
	w := newWall(t)
	return w, w.reader(t)
}

func take(r *Log, c Conv, evs ...[]byte) {
	for _, e := range evs {
		_, _, _ = r.Ingest(c, e)
	}
}

func cell(r *Log, c Conv, x, y int) int {
	wl := r.PixelWallOf(c)
	if !wl.Configured || y*wl.Settings.Width+x >= len(wl.Cells) {
		return -1
	}
	return int(wl.Cells[y*wl.Settings.Width+x])
}

// (a) two writes to one cell whose ts and lamport go opposite ways: the last writer is the one the log orders last
func TestTheLastWriterOfACellIsByLamportNotByTheClockOfTheWriter(t *testing.T) {
	w, r := newWall16(t)
	c := w.c
	take(r, c, pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)),
		pixEvent(t, w.x, c, 1, 20, t0+9000, pixSet(5, 5, 7)), // the later clock, the earlier place in the log
		pixEvent(t, w.y, c, 1, 30, t0+1000, pixSet(5, 5, 9)))
	if got := cell(r, c, 5, 5); got != 9 {
		t.Fatalf("the cell is %d: the write placed later in the log (lamport 30) is 9", got)
	}
	// and the timelapse follows the same order
	fr, _ := r.PixelFrames(c, 0, 10)
	if len(fr) != 2 || fr[0].Color != 7 || fr[1].Color != 9 {
		t.Fatalf("timelapse %+v", fr)
	}
}

// (b) the same lamport: the larger event id is placed last
func TestWithTheSameLamportTheLargerIdWins(t *testing.T) {
	w, r := newWall16(t)
	c := w.c
	a := pixEvent(t, w.x, c, 1, 20, t0+1000, pixSet(6, 6, 3))
	b := pixEvent(t, w.y, c, 1, 20, t0+1000, pixSet(6, 6, 11))
	take(r, c, pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)), a, b)
	ida, idb := mustEvent(t, a).String(), mustEvent(t, b).String()
	want := 3
	if idb > ida {
		want = 11
	}
	if got := cell(r, c, 6, 6); got != want {
		t.Fatalf("cell %d, want %d (ids %s, %s)", got, want, ida, idb)
	}
	// whichever came first
	r2 := w.reader(t)
	take(r2, c, b, a, pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)))
	if got := cell(r2, c, 6, 6); got != want {
		t.Fatalf("in the other order: %d, want %d", got, want)
	}
}

// (c) the settings in force for a pixel are the latest one BEFORE it in the log, not the latest there is
func TestThePixelsRateIsTheSettingsBeforeItNotTheLatest(t *testing.T) {
	w, r := newWall16(t)
	c := w.c
	take(r, c,
		pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)),
		pixEvent(t, w.x, c, 1, 20, t0+1000, pixSet(1, 1, 1)),
		pixEvent(t, w.x, c, 2, 25, t0+16000, pixSet(2, 2, 2)),          // 15 s later, placed under the 60 s settings: not counted
		pixEvent(t, w.f, c, 3, 30, t0+17000, pixCfg(true, 16, 16, 10)), // later the wall goes to 10 s
	)
	if got := countedBy(r, c, w.x); got != 1 {
		t.Fatalf("x has %d counted: the second pixel sits under the 60 s settings", got)
	}
	// a pixel that sits after the new settings is judged by them
	take(r, c, pixEvent(t, w.x, c, 3, 40, t0+32000, pixSet(3, 3, 3)))
	if got := countedBy(r, c, w.x); got != 2 {
		t.Fatalf("x has %d counted after the 10 s settings, want 2", got)
	}
	if got := cell(r, c, 2, 2); got != PixelEmpty {
		t.Fatalf("the refused pixel is on the wall: %d", got)
	}
}

// (d) a wall that is switched off counts nothing placed while it is off, and counts again when it is switched on
func TestASwitchedOffWallCountsNoPixels(t *testing.T) {
	w, r := newWall16(t)
	c := w.c
	take(r, c,
		pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 10)),
		pixEvent(t, w.x, c, 1, 20, t0+1000, pixSet(1, 1, 1)),
		pixEvent(t, w.f, c, 3, 30, t0+2000, pixCfg(false, 16, 16, 10)),
		pixEvent(t, w.y, c, 1, 40, t0+3000, pixSet(2, 2, 2)), // while it is off
		pixEvent(t, w.f, c, 4, 50, t0+4000, pixCfg(true, 16, 16, 10)),
		pixEvent(t, w.z, c, 1, 60, t0+5000, pixSet(3, 3, 3)),
	)
	if got := r.PixelWallOf(c); got.Counted != 2 || got.Cells[2*16+2] != PixelEmpty || got.Cells[1*16+1] != 1 || got.Cells[3*16+3] != 3 {
		t.Fatalf("wall %+v", got)
	}
}

// (e) the boundary of the interval: exactly the interval later counts, a millisecond short does not
func TestAPixelExactlyAnIntervalLaterCountsAndOneMillisecondShortDoesNot(t *testing.T) {
	w, r := newWall16(t)
	c := w.c
	take(r, c,
		pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)),
		pixEvent(t, w.x, c, 1, 20, t0+1000, pixSet(1, 1, 1)),
		pixEvent(t, w.x, c, 2, 21, t0+1000+59999, pixSet(2, 2, 2)), // one millisecond short
	)
	if got := countedBy(r, c, w.x); got != 1 {
		t.Fatalf("59.999 s later counted: %d", got)
	}
	take(r, c, pixEvent(t, w.x, c, 3, 22, t0+1000+60000, pixSet(3, 3, 3))) // exactly an interval after the counted one
	if got := countedBy(r, c, w.x); got != 2 {
		t.Fatalf("exactly 60 s after the counted one: %d counted, want 2", got)
	}
}

// (f) the 4097th pixel of one author does not count
func TestOnly4096PixelsOfOneAuthorCount(t *testing.T) {
	w, r := newWall16(t)
	c := w.c
	evs := [][]byte{pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 10))}
	// the pixels are confirmed by two members who write all along (otherwise sixteen would count, pixelwall.md §9.1)
	rec := pixelsOf(w.x, MaxPixelCounted+1, t0+1000, 10000)
	last := t0 + 1000 + int64(MaxPixelCounted+1)*10000
	rec = append(rec, witnessesBetween(w.y, w.z, t0+5000, last+20000, 20*60000)...)
	evs = append(evs, lay(t, c, 100, rec)...)
	r.ImportHistory(c, evs)
	if got := countedBy(r, c, w.x); got != MaxPixelCounted {
		t.Fatalf("%d pixels of one author counted, want exactly %d", got, MaxPixelCounted)
	}
}

// (g) the rate is walked in the order of the author's seq, not of the lamport they chose
func TestTheRateIsWalkedBySeqNotByLamport(t *testing.T) {
	w, r := newWall16(t)
	c := w.c
	take(r, c,
		pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)),
		pixEvent(t, w.x, c, 1, 40, t0+61000, pixSet(1, 1, 1)), // seq 1 is the later date, the later lamport
		pixEvent(t, w.x, c, 2, 20, t0+1000, pixSet(2, 2, 2)),  // seq 2: dated before seq 1, the earlier lamport
	)
	// by seq: seq 1 counts, seq 2 is 60 s before it: not counted. By lamport it would be the other way and both count.
	if got := countedBy(r, c, w.x); got != 1 {
		t.Fatalf("%d counted; the walk is by seq: the pixel dated before the counted one does not count", got)
	}
}

// a date ahead of everyone is contradicted by the members who write after it; until they do, nothing contradicts it (the
// residual of pixelwall.md §4: a lone liar on a wall nobody else uses gains at most one chain of 4096, and loses it as soon as
// two members write)
func TestADateAheadOfTheMembersIsRefusedOnceTheyHaveWrittenAfterIt(t *testing.T) {
	w, r := newWall16(t)
	c := w.c
	take(r, c,
		pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 300)),
		pixEvent(t, w.y, c, 1, 20, t0+1000, pixSet(1, 1, 1)),
		pixEvent(t, w.z, c, 1, 21, t0+2000, pixSet(2, 2, 2)),
		pixEvent(t, w.x, c, 1, 22, t0+3000+10*60*1000, pixSet(3, 3, 3)), // placed after them, dated ten minutes ahead
	)
	if got := countedBy(r, c, w.x); got != 1 {
		t.Fatalf("nothing contradicts the date yet: %d", got)
	}
	// two members write after it, with the time of their own moment
	take(r, c,
		pixEvent(t, w.y, c, 2, 30, t0+3200, pixSet(4, 4, 4)),
		pixEvent(t, w.z, c, 2, 31, t0+3300, pixSet(5, 5, 5)),
	)
	if got := countedBy(r, c, w.x); got != 0 {
		t.Fatalf("a date ten minutes ahead of two members who wrote after it counted: %d", got)
	}
	// an honest date that agrees with them counts
	take(r, c, pixEvent(t, w.x, c, 2, 32, t0+3500, pixSet(6, 6, 6)))
	if got := countedBy(r, c, w.x); got != 1 {
		t.Fatalf("an honest date: %d", got)
	}
	// a date far behind the settings is contradicted by the one who made them (counts for two)
	take(r, c, pixEvent(t, w.x, c, 3, 33, t0-10*60*1000, pixSet(7, 7, 7)))
	if got := countedBy(r, c, w.x); got != 1 {
		t.Fatalf("a back-dated pixel counted: %d", got)
	}
}
