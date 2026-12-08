package convlog

import (
	"errors"
	"math/rand"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/echofog/echofog-core/pkg/api/types"
)

// ---- MSG-FUN-2b: protection for large open spaces (pixelwall.md §9) --------------------------------------------------

type protectWorld struct {
	*wallWorld
	m account // a moderator
}

// newProtect: the wall's world plus a moderator m (role "moderator": may delete other people's messages)
func newProtect(t *testing.T) *protectWorld {
	t.Helper()
	w := &wallWorld{f: newAccount(t), x: newAccount(t), y: newAccount(t), z: newAccount(t), s: newAccount(t), outsider: newAccount(t)}
	m := newAccount(t)
	clk := t0 + 5000
	w.clk = &clk
	w.rules = testRules{founder: w.f.id}
	w.c = Group("g-protect")
	w.lf = w.replica(t, w.f)
	w.lx = w.replica(t, w.x)
	w.roster = member(t, w.lf, w.c, roster(w.f, "owner", w.x, "member", w.y, "member", w.z, "member", w.s, "subscriber", m, "moderator"))
	ingest(t, w.lx, w.c, w.roster)
	return &protectWorld{wallWorld: w, m: m}
}

func pixClear(target account) []byte {
	return encodeBody(&PixelBody{Op: &PixelBody_Clear{Clear: &PixelClear{Author: target.pub}}})
}

// at is one record of a timeline: who signs it, when by their clock, what
type at struct {
	a    account
	ts   int64
	body []byte
}

// lay signs a timeline as honest clients write it: seq counts per author, and the lamport follows the order of the
// dates (a client that has seen a record writes a larger lamport and a later date). start is the first lamport.
func lay(t *testing.T, c Conv, start uint64, recs []at) [][]byte {
	t.Helper()
	sorted := append([]at(nil), recs...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].ts < sorted[j].ts })
	seq := map[string]uint64{}
	var out [][]byte
	for i, r := range sorted {
		seq[string(r.a.pub)]++
		out = append(out, pixEvent(t, r.a, c, seq[string(r.a.pub)]+10, start+uint64(i), r.ts, r.body))
	}
	return out
}

// n pixels of one author an interval apart, one cell each
func pixelsOf(a account, n int, ts0, step int64) []at {
	var out []at
	for i := 0; i < n; i++ {
		out = append(out, at{a, ts0 + int64(i)*step, pixSet(uint32(i%16), uint32(i/16%16), uint32(1+i%15))})
	}
	return out
}

// two members who write every `every` ms between from and to
func witnessesBetween(y, z account, from, to, every int64) []at {
	var out []at
	for ts := from; ts <= to; ts += every {
		out = append(out, at{y, ts, pixSet(uint32(ts/every%16), 14, 3)}, at{z, ts + 1000, pixSet(uint32(ts/every%16), 13, 4)})
	}
	return out
}

func unconfirmedOf(l *Log, c Conv, a account) int {
	fr, _ := l.PixelFrames(c, 0, 1<<20)
	n := 0
	for _, f := range fr {
		if f.Author == a.id.String() && !f.Confirmed {
			n++
		}
	}
	return n
}

// at most sixteen unconfirmed pixels count per author: alone, or with one witness, a signer gets sixteen
func TestAtMostSixteenUnconfirmedPixelsOfOneAuthorCount(t *testing.T) {
	w := newProtect(t)
	c := w.c
	r := w.reader(t)
	take(r, c, pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)))
	r.ImportHistory(c, lay(t, c, 100, pixelsOf(w.x, 200, t0+1000, 60000)))
	if got := countedBy(r, c, w.x); got != MaxPixelUnconfirmed {
		t.Fatalf("a lone signer has %d counted, want %d", got, MaxPixelUnconfirmed)
	}
	if got := unconfirmedOf(r, c, w.x); got != MaxPixelUnconfirmed {
		t.Fatalf("%d of them unconfirmed, want all %d", got, MaxPixelUnconfirmed)
	}
	if got := r.PixelUnconfirmed(c, w.x.id); got != MaxPixelUnconfirmed {
		t.Fatalf("PixelUnconfirmed %d", got)
	}
	// one witness is not enough
	take(r, c, pixEvent(t, w.y, c, 1, 400, t0+1000+200*60000, pixSet(0, 15, 2)))
	if got := countedBy(r, c, w.x); got != MaxPixelUnconfirmed {
		t.Fatalf("with one witness: %d counted", got)
	}
}

// two members who wrote near it confirm a pixel; then the limit does not hold it
func TestTwoWitnessesConfirmAndTheLimitReleases(t *testing.T) {
	w := newProtect(t)
	c := w.c
	r := w.reader(t)
	take(r, c, pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)))
	chain := pixelsOf(w.x, 40, t0+1000, 60000) // 40 minutes of pixels, one a minute
	r.ImportHistory(c, lay(t, c, 100, chain))
	if got := countedBy(r, c, w.x); got != MaxPixelUnconfirmed {
		t.Fatalf("before the witnesses: %d", got)
	}
	// y and z write every ten minutes, in time with the pixels (the same timeline)
	r.ImportHistory(c, lay(t, c, 100, append(chain, witnessesBetween(w.y, w.z, t0+30000, t0+1000+41*60000, 10*60000)...)))
	if got := countedBy(r, c, w.x); got != 40 {
		t.Fatalf("with two witnesses near every pixel: %d counted, want 40", got)
	}
	if got := unconfirmedOf(r, c, w.x); got != 0 {
		t.Fatalf("%d still unconfirmed", got)
	}
}

func TestAPixelNobodyWroteNearStaysUnconfirmedAndTheCellIsPending(t *testing.T) {
	w := newProtect(t)
	c := w.c
	r := w.reader(t)
	take(r, c,
		pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)),
		pixEvent(t, w.x, c, 1, 20, t0+1000, pixSet(2, 2, 5)),
		pixEvent(t, w.y, c, 1, 30, t0+1500, pixSet(7, 7, 6)), // one witness after x's pixel
	)
	wall := r.PixelWallOf(c)
	if len(wall.Pending) != len(wall.Cells) {
		t.Fatalf("the wall does not say which cells are pending: %d of %d", len(wall.Pending), len(wall.Cells))
	}
	if wall.Cells[2*16+2] != 5 || wall.Pending[2*16+2] != 1 {
		t.Fatalf("x's cell %d, pending %d: nobody wrote after it, so it is unconfirmed", wall.Cells[2*16+2], wall.Pending[2*16+2])
	}
	// y's pixel has nobody after it
	if wall.Pending[7*16+7] != 1 {
		t.Fatalf("y's cell has no witness")
	}
	// the owner writes settings again after them: the author of the settings counts twice
	take(r, c, pixEvent(t, w.f, c, 3, 50, t0+3000, pixCfg(true, 16, 16, 60)))
	wall = r.PixelWallOf(c)
	if wall.Pending[2*16+2] != 0 || wall.Pending[7*16+7] != 0 {
		t.Fatalf("the owner's later settings confirm them: %v %v", wall.Pending[2*16+2], wall.Pending[7*16+7])
	}
	fr, _ := r.PixelFrames(c, 0, 10)
	for _, f := range fr {
		if !f.Confirmed {
			t.Fatalf("a frame is not confirmed: %+v", f)
		}
	}
}

func TestOnlyOtherAuthorsNearInTimeConfirm(t *testing.T) {
	w := newProtect(t)
	c := w.c
	r := w.reader(t)
	take(r, c,
		pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)),
		pixEvent(t, w.x, c, 1, 20, t0+1000, pixSet(2, 2, 5)),
		pixEvent(t, w.x, c, 2, 21, t0+1000+60000, pixSet(3, 2, 5)), // the author's own later record: no witness
	)
	if unconfirmedOf(r, c, w.x) != 2 {
		t.Fatal("a signer confirmed its own pixel")
	}
	// two members write three hours after: not near in time (W is an hour), so no confirmation
	take(r, c,
		pixEvent(t, w.y, c, 1, 30, t0+3*3600*1000, pixSet(7, 7, 6)),
		pixEvent(t, w.z, c, 1, 31, t0+3*3600*1000+1000, pixSet(8, 8, 7)),
	)
	if unconfirmedOf(r, c, w.x) != 2 {
		t.Fatal("records three hours later confirmed")
	}
	// two members write within the hour: confirmed
	take(r, c,
		pixEvent(t, w.y, c, 2, 40, t0+20*60*1000, pixSet(9, 9, 6)),
		pixEvent(t, w.z, c, 2, 41, t0+20*60*1000+1000, pixSet(10, 10, 7)),
	)
	if got := unconfirmedOf(r, c, w.x); got != 0 {
		t.Fatalf("%d still unconfirmed after two members wrote within the hour", got)
	}
}

// the state, with the limit and the confirmations, is the same in any order of delivery
func TestConfirmationsAndTheLimitAreTheSameInAnyOrder(t *testing.T) {
	w := newProtect(t)
	c := w.c
	evs := [][]byte{pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60))}
	rec := pixelsOf(w.x, 30, t0+1000, 60000)
	rec = append(rec, witnessesBetween(w.y, w.z, t0+30000, t0+1000+32*60000, 8*60000)...)
	rec = append(rec, at{w.m, t0 + 20*60000, pixClear(w.y)}) // a moderator takes back y's pixels half way
	evs = append(evs, lay(t, c, 100, rec)...)
	ref := w.reader(t)
	ref.ImportHistory(c, evs)
	want := viewOf(ref, c)
	for round := 0; round < 30; round++ {
		order := append([][]byte(nil), evs...)
		rand.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
		r := w.reader(t)
		*w.clk = t0 + int64(rand.Intn(1<<30)) - (1 << 29)
		if round%2 == 0 {
			ingestAll(r, c, order)
		} else {
			r.ImportHistory(c, order)
		}
		r.RebuildIfNeeded(c)
		if got := viewOf(r, c); !reflect.DeepEqual(got, want) {
			t.Fatalf("round %d: another wall\n got %+v\nwant %+v", round, got.Wall, want.Wall)
		}
	}
	*w.clk = t0 + 5000
}

// ---- taking back every pixel of an author --------------------------------------------------------------------------

func TestAModeratorTakesBackEveryPixelOfAnAuthorPlacedBeforeIt(t *testing.T) {
	w := newProtect(t)
	c := w.c
	r := w.reader(t)
	take(r, c,
		pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)),
		pixEvent(t, w.x, c, 1, 20, t0+1000, pixSet(1, 1, 5)),
		pixEvent(t, w.x, c, 2, 21, t0+1000+60000, pixSet(2, 2, 5)),
		pixEvent(t, w.y, c, 1, 22, t0+2000, pixSet(3, 3, 6)),
	)
	if countedBy(r, c, w.x) != 2 {
		t.Fatal("x's pixels do not count before the clear")
	}
	take(r, c, pixEvent(t, w.m, c, 1, 30, t0+2*60000, pixClear(w.x)))
	if got := countedBy(r, c, w.x); got != 0 {
		t.Fatalf("x has %d pixels after the moderator took them back", got)
	}
	wall := r.PixelWallOf(c)
	if wall.Cells[1*16+1] != PixelEmpty || wall.Cells[2*16+2] != PixelEmpty || wall.Cells[3*16+3] != 6 {
		t.Fatalf("the wall: %v %v %v", wall.Cells[1*16+1], wall.Cells[2*16+2], wall.Cells[3*16+3])
	}
	if wall.Counted != 1 {
		t.Fatalf("%d counted, want y's one", wall.Counted)
	}
	// a pixel of the same author placed after the clear counts again (the group removes a member for good)
	take(r, c, pixEvent(t, w.x, c, 3, 40, t0+4*60000, pixSet(4, 4, 7)))
	if got := countedBy(r, c, w.x); got != 1 {
		t.Fatalf("a pixel after the clear: %d", got)
	}
	// the clear placed BEFORE a pixel in the log does not take it back, whenever it arrives
	r2 := w.reader(t)
	late := pixEvent(t, w.x, c, 1, 50, t0+1000, pixSet(5, 5, 8))
	take(r2, c, pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)), late, pixEvent(t, w.m, c, 1, 45, t0+500, pixClear(w.x)))
	if got := countedBy(r2, c, w.x); got != 1 {
		t.Fatalf("a clear placed before the pixel took it back: %d", got)
	}
}

func TestOnlyAModeratorsClearCountsAndItIsInTheModerationLog(t *testing.T) {
	w := newProtect(t)
	c := w.c
	r := w.reader(t)
	take(r, c,
		pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)),
		pixEvent(t, w.x, c, 1, 20, t0+1000, pixSet(1, 1, 5)),
		pixEvent(t, w.y, c, 1, 21, t0+2000, pixClear(w.x)), // a member: no right to delete other people's messages
		pixEvent(t, w.s, c, 1, 22, t0+2000, pixClear(w.x)), // a subscriber
	)
	if got := countedBy(r, c, w.x); got != 1 {
		t.Fatalf("a member's clear took the pixels: %d", got)
	}
	take(r, c, pixEvent(t, w.m, c, 1, 30, t0+3000, pixClear(w.x)))
	if got := countedBy(r, c, w.x); got != 0 {
		t.Fatalf("the moderator's clear did not: %d", got)
	}
	// the owner may too, and an own pixel may be taken back by oneself only through a moderator
	log := r.ModLog(c, 50)
	var found bool
	for _, e := range log {
		if e.Action == "pixel-clear" {
			found = true
			if e.Actor != w.m.id.String() || e.Target != w.x.id.String() {
				t.Fatalf("the line of the log: %+v", e)
			}
		}
	}
	if !found {
		t.Fatalf("no pixel-clear line in the moderation log: %+v", log)
	}
	// a clear is no witness: x's pixel is not confirmed by moderators' clears
	r2 := w.reader(t)
	take(r2, c, pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)), pixEvent(t, w.x, c, 1, 20, t0+1000, pixSet(1, 1, 5)),
		pixEvent(t, w.m, c, 1, 30, t0+2000, pixClear(w.y)), pixEvent(t, w.f, c, 3, 31, t0+2500, pixClear(w.z)))
	if unconfirmedOf(r2, c, w.x) != 1 {
		t.Fatal("clears confirmed a pixel")
	}
	// bad bodies
	for name, b := range map[string][]byte{
		"short key": encodeBody(&PixelBody{Op: &PixelBody_Clear{Clear: &PixelClear{Author: w.x.pub[:5]}}}),
		"no key":    encodeBody(&PixelBody{Op: &PixelBody_Clear{Clear: &PixelClear{}}}),
	} {
		if _, ok := decodePixel(b); ok {
			t.Errorf("%s: taken", name)
		}
	}
	if _, ok := decodePixel(pixClear(w.x)); !ok {
		t.Error("a good clear is refused")
	}
}

func TestAnHonestClientStopsAtTheLimitAndTellsHowMany(t *testing.T) {
	w := newProtect(t)
	c := w.c
	cfg, _, err := w.lf.AppendPixelSettings(c, PixelSettings{Enabled: true, Width: 16, Height: 16, IntervalSecs: 10})
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, w.lx, c, cfg)
	var mine [][]byte
	for i := 0; i < MaxPixelUnconfirmed; i++ {
		*w.clk += 11000
		raw, _, err := w.lx.AppendPixel(c, i%16, i/16, 1+i%15)
		if err != nil {
			t.Fatalf("pixel %d: %v", i, err)
		}
		mine = append(mine, raw)
	}
	if got := w.lx.PixelUnconfirmed(c, w.x.id); got != MaxPixelUnconfirmed {
		t.Fatalf("unconfirmed %d", got)
	}
	*w.clk += 11000
	if _, _, err := w.lx.AppendPixel(c, 3, 3, 3); err != ErrPixelUnconfirmed {
		t.Fatalf("the 17th: %v", err)
	}
	// a moderator who takes the pixels back (the ones the moderator has seen) also frees the author
	for _, raw := range mine {
		ingest(t, w.lf, c, raw)
	}
	cl, _, err := w.lf.AppendPixelClear(c, w.x.pub)
	if err != nil {
		t.Fatalf("the owner takes the pixels back: %v", err)
	}
	ingest(t, w.lx, c, cl)
	if _, _, err := w.lx.AppendPixel(c, 3, 3, 3); err != nil {
		t.Fatalf("after the clear: %v", err)
	}
	if _, _, err := w.lx.AppendPixelClear(c, w.y.pub); err == nil {
		t.Fatal("a member took back the pixels of another")
	}
	_ = types.PeerID{}
	_ = time.Now
}

func TestTheLimitIsSixteenAndTheWindowIsAnHour(t *testing.T) {
	if MaxPixelUnconfirmed != 16 {
		t.Fatalf("the limit of unconfirmed pixels is %d, the spec says 16", MaxPixelUnconfirmed)
	}
	if pixelConfirmMinMs != 60*60*1000 {
		t.Fatalf("the window is %d ms, the spec says an hour", pixelConfirmMinMs)
	}
	w := newProtect(t)
	c := w.c
	for _, tc := range []struct {
		name string
		gap  int64
		want int
	}{{"59 minutes", 59 * 60000, 0}, {"exactly an hour", 60 * 60000, 0}, {"61 minutes", 61 * 60000, 1}} {
		r := w.reader(t)
		// settings are older than the pixel by more than the window, so only y and z can confirm
		take(r, c, pixEvent(t, w.f, c, 2, 10, t0-10*3600*1000, pixCfg(true, 16, 16, 60)),
			pixEvent(t, w.x, c, 1, 20, t0, pixSet(1, 1, 5)),
			pixEvent(t, w.y, c, 1, 30, t0+tc.gap, pixSet(2, 2, 6)),
			pixEvent(t, w.z, c, 1, 31, t0+tc.gap, pixSet(3, 3, 7)))
		got := unconfirmedOf(r, c, w.x)
		// a record at exactly the end of the window still confirms; one a minute past it does not
		want := 0
		if tc.gap > 60*60000 {
			want = 1
		}
		if got != want {
			t.Errorf("%s: unconfirmed %d, want %d", tc.name, got, want)
		}
	}
}

// a pixel refused by the limit does not move the author's clock: the next one is judged by the last that counted
func TestARefusedUnconfirmedPixelDoesNotMoveTheClock(t *testing.T) {
	w := newProtect(t)
	c := w.c
	r := w.reader(t)
	take(r, c, pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)))
	var evs [][]byte
	for i := 0; i < MaxPixelUnconfirmed; i++ { // sixteen, a minute apart, nobody near them
		evs = append(evs, pixEvent(t, w.x, c, uint64(i+1), uint64(100+i), t0+1000+int64(i)*60000, pixSet(uint32(i), 0, 1)))
	}
	// the later ones come two hours after, so none of the witnesses is near the first sixteen (the window is an hour)
	last := t0 + 1000 + int64(MaxPixelUnconfirmed-1)*60000 + 2*3600*1000
	// seq 17: no witness after it in the log; seq 18: placed earlier in the log, with two witnesses after it
	evs = append(evs, pixEvent(t, w.x, c, 17, 900, last+95000, pixSet(0, 1, 2)))
	evs = append(evs, pixEvent(t, w.x, c, 18, 500, last+100000, pixSet(1, 1, 3)))
	evs = append(evs, pixEvent(t, w.y, c, 1, 600, last+101000, pixSet(5, 5, 4)), pixEvent(t, w.z, c, 1, 601, last+102000, pixSet(6, 6, 5)))
	r.ImportHistory(c, evs)
	fr, _ := r.PixelFrames(c, 0, 100)
	var got18 bool
	for _, f := range fr {
		if f.X == 1 && f.Y == 1 && f.Color == 3 {
			got18 = true
		}
	}
	if !got18 {
		t.Fatalf("the confirmed pixel (seq 18) 100 s after the last counted one was refused: the refused seq 17 moved the clock")
	}
}

// ---- the return of MSG-FUN-2b: the edges of the window, two clears, the budget of a clear -----------------------------

// witnesses who wrote a little BEFORE the pixel by their clocks (within the tolerance) still confirm it: the window opens at ts - tol
func TestAWitnessDatedJustBeforeThePixelStillConfirmsIt(t *testing.T) {
	w := newProtect(t)
	c := w.c
	r := w.reader(t)
	// interval 60 s: the tolerance is 15 s
	take(r, c, pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)),
		pixEvent(t, w.x, c, 1, 20, t0+20000, pixSet(2, 2, 5)),
		pixEvent(t, w.y, c, 1, 30, t0+20000-10000, pixSet(7, 7, 6)), // 10 s before it by the clock: inside the tolerance
		pixEvent(t, w.z, c, 1, 31, t0+20000-9000, pixSet(8, 8, 7)),
	)
	if got := unconfirmedOf(r, c, w.x); got != 0 {
		t.Fatalf("witnesses dated inside the tolerance before the pixel did not confirm it (%d unconfirmed)", got)
	}
}

// the window is the longer of an hour and twice the interval: with an interval of an hour, 90 minutes still confirm and 130 do not
func TestTheWindowIsTwiceTheIntervalWhenThatIsLonger(t *testing.T) {
	for _, tc := range []struct {
		name  string
		after int64 // ms after the pixel
		want  int   // unconfirmed
	}{{"90 minutes", 90 * 60000, 0}, {"130 minutes", 130 * 60000, 1}} {
		w := newProtect(t)
		c := w.c
		r := w.reader(t)
		take(r, c, pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 3600)),
			pixEvent(t, w.x, c, 1, 20, t0+1000, pixSet(2, 2, 5)),
			pixEvent(t, w.y, c, 1, 30, t0+1000+tc.after, pixSet(7, 7, 6)),
			pixEvent(t, w.z, c, 1, 31, t0+1000+tc.after+1000, pixSet(8, 8, 7)),
		)
		// x's own pixel is the only one in question; the settings of the owner are before it, not after
		fr, _ := r.PixelFrames(c, 0, 10)
		got := 0
		for _, f := range fr {
			if f.Author == w.x.id.String() && !f.Confirmed {
				got++
			}
		}
		if got != tc.want {
			t.Fatalf("%s later: %d unconfirmed, want %d", tc.name, got, tc.want)
		}
	}
}

// of two clears of one author the LATER one in the order decides what it reaches
func TestTheLaterOfTwoClearsOfOneAuthorDecides(t *testing.T) {
	w := newProtect(t)
	c := w.c
	r := w.reader(t)
	take(r, c,
		pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)),
		pixEvent(t, w.x, c, 1, 20, t0+1000, pixSet(2, 2, 5)),
		pixEvent(t, w.m, c, 1, 30, t0+30000, pixClear(w.x)),
		pixEvent(t, w.x, c, 2, 40, t0+70000, pixSet(3, 3, 6)), // after the first clear: it counted so far
		pixEvent(t, w.m, c, 2, 50, t0+100000, pixClear(w.x)),
	)
	if got := countedBy(r, c, w.x); got != 0 {
		t.Fatalf("the second clear left %d pixels of the author", got)
	}
	// a pixel after the second one counts again
	take(r, c, pixEvent(t, w.x, c, 3, 60, t0+200000, pixSet(4, 4, 7)))
	if got := countedBy(r, c, w.x); got != 1 {
		t.Fatalf("a pixel after the last clear: %d counted", got)
	}
}

// a clear costs the budget of the settings (64 a moderator): the sixty-fifth is not kept
func TestAClearUsesTheBudgetOfTheSettings(t *testing.T) {
	w := newProtect(t)
	c := w.c
	r := w.reader(t)
	take(r, c, pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)))
	for i := 0; i < MaxPixelCfgs; i++ {
		if _, _, err := r.Ingest(c, pixEvent(t, w.m, c, uint64(i+1), uint64(100+i), t0+int64(i)*1000, pixClear(w.x))); err != nil {
			t.Fatalf("clear %d: %v", i, err)
		}
	}
	_, _, err := r.Ingest(c, pixEvent(t, w.m, c, uint64(MaxPixelCfgs+1), uint64(100+MaxPixelCfgs), t0+int64(MaxPixelCfgs)*1000, pixClear(w.x)))
	if !errors.Is(err, ErrQuota) {
		t.Fatalf("the clear beyond the budget: %v", err)
	}
}
