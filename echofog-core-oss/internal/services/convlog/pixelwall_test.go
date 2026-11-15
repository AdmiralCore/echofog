package convlog

import (
	"bytes"
	"errors"
	"math/rand"
	"reflect"
	"testing"
	"time"
)

// ---- MSG-FUN-2: the pixel wall -----------------------------------------------------------------------------------

const t0 = int64(1793664000000) // ms: the clock of these tests

func pixSet(x, y, color uint32) []byte {
	return encodeBody(&PixelBody{Op: &PixelBody_Set{Set: &PixelSet{X: x, Y: y, Color: color}}})
}

func pixCfg(enabled bool, w, h, secs uint32) []byte {
	return encodeBody(&PixelBody{Op: &PixelBody_Cfg{Cfg: &PixelCfg{Enabled: enabled, Width: w, Height: h, IntervalSecs: secs}}})
}

// pixEvent signs a pixel record as author a with the fields the test chooses: what a modified client sends.
func pixEvent(t *testing.T, a account, c Conv, seq, lamport uint64, ts int64, body []byte) []byte {
	t.Helper()
	e := &Event{Conv: c.ID[:], Author: a.pub, Seq: seq, Lamport: lamport, TsMs: ts, Kind: KindPixel, Body: body}
	if err := Sign(e, func(m []byte) ([]byte, error) { return signWith(a, m), nil }); err != nil {
		t.Fatal(err)
	}
	raw, err := Encode(e)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

type wallWorld struct {
	f, x, y, z, s, outsider account
	rules                   testRules
	c                       Conv
	roster                  []byte
	clk                     *int64 // ms, shared by the replicas
	lf, lx                  *Log
}

// newWall: an owner f, members x, y, z and a subscriber s (no right to write); the outsider is in none.
func newWall(t *testing.T) *wallWorld {
	t.Helper()
	w := &wallWorld{f: newAccount(t), x: newAccount(t), y: newAccount(t), z: newAccount(t), s: newAccount(t), outsider: newAccount(t)}
	clk := t0 + 5000
	w.clk = &clk
	w.rules = testRules{founder: w.f.id}
	w.c = Group("g-wall")
	w.lf = w.replica(t, w.f)
	w.lx = w.replica(t, w.x)
	w.roster = member(t, w.lf, w.c, roster(w.f, "owner", w.x, "member", w.y, "member", w.z, "member", w.s, "subscriber"))
	ingest(t, w.lx, w.c, w.roster)
	return w
}

func (w *wallWorld) replica(t *testing.T, a account) *Log {
	l := groupReplica(t, a, w.rules)
	l.now = func() time.Time { return time.UnixMilli(*w.clk) }
	return l
}

// reader is a fresh replica of someone who holds the group's roster.
func (w *wallWorld) reader(t *testing.T) *Log {
	r := w.replica(t, newAccount(t))
	ingest(t, r, w.c, w.roster)
	return r
}

type wallView struct {
	Wall   PixelWall
	Frames []PixelFrame
	Total  int
}

func viewOf(l *Log, c Conv) wallView {
	fr, total := l.PixelFrames(c, 0, 1<<20)
	return wallView{Wall: l.PixelWallOf(c), Frames: fr, Total: total}
}

// ---- the same wall in any order ----------------------------------------------------------------------------------

func TestPixelWallIsTheSameInAnyOrderOfDelivery(t *testing.T) {
	w := newWall(t)
	c := w.c
	var evs [][]byte
	add := func(a account, seq, lamport uint64, ts int64, body []byte) {
		evs = append(evs, pixEvent(t, a, c, seq, lamport, ts, body))
	}
	// settings: 16x16, 60 s; later 32x32, 30 s
	add(w.f, 2, 10, t0, pixCfg(true, 16, 16, 60))
	// the same cell by three members: the last writer is the one with the larger lamport, then the larger id
	add(w.x, 1, 20, t0+1000, pixSet(3, 3, 5))
	add(w.y, 1, 25, t0+2000, pixSet(3, 3, 6))
	add(w.z, 1, 25, t0+2500, pixSet(3, 3, 7))  // the same lamport as y: the id decides
	add(w.x, 2, 30, t0+10000, pixSet(4, 4, 1)) // too soon after x's first: not counted
	add(w.x, 3, 31, t0+62000, pixSet(4, 4, 2)) // counted
	add(w.y, 2, 32, t0+70000, pixSet(15, 15, 9))
	add(w.f, 3, 40, t0+80000, pixCfg(true, 32, 32, 30)) // the wall grows
	add(w.z, 2, 41, t0+90000, pixSet(31, 31, 4))
	add(w.z, 3, 42, t0+100000, pixSet(0, 0, 3)) // 10 s after z's last: not counted (30 s)
	add(w.y, 3, 43, t0+120000, pixSet(16, 0, 8))
	add(w.x, 4, 5, t0+130000, pixSet(1, 1, 1)) // lamport 5: before the settings, so no wall yet: not counted
	add(w.f, 4, 50, t0+140000, pixCfg(true, 32, 32, 30))
	ref := w.reader(t)
	for _, r := range evs {
		_, _, _ = ref.Ingest(c, r)
	}
	want := viewOf(ref, c)
	if want.Wall.Counted == 0 || want.Total != want.Wall.Counted {
		t.Fatalf("the reference wall is empty: %+v", want.Wall)
	}
	if got := want.Wall.Cells[3*want.Wall.Settings.Width+3]; got != 6 && got != 7 {
		t.Fatalf("the contested cell holds %d", got)
	}
	for round := 0; round < 40; round++ {
		order := append([][]byte(nil), evs...)
		rand.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
		r := w.reader(t)
		if round%2 == 0 {
			ingestAll(r, c, order) // pushed
		} else {
			r.ImportHistory(c, order) // a sync page or a group file
		}
		r.RebuildIfNeeded(c)
		if got := viewOf(r, c); !reflect.DeepEqual(got, want) {
			t.Fatalf("round %d: the wall differs\n got %+v\nwant %+v", round, got.Wall, want.Wall)
		}
	}
	// the cell the three of them wrote is the one the order of the log says, the same one everywhere
	if want.Wall.Settings.Width != 32 || want.Wall.Settings.IntervalSecs != 30 {
		t.Fatalf("settings in force: %+v", want.Wall.Settings)
	}
}

// ---- the rate is judged by the receiver ---------------------------------------------------------------------------

func TestTheReceiverCountsOnePixelPerIntervalWhateverTheSenderSends(t *testing.T) {
	w := newWall(t)
	c := w.c
	cfg, _, err := w.lf.AppendPixelSettings(c, PixelSettings{Enabled: true, Width: 16, Height: 16, IntervalSecs: 60})
	if err != nil {
		t.Fatalf("AppendPixelSettings: %v", err)
	}
	r := w.reader(t)
	ingest(t, r, c, cfg)
	// a modified client sends ten pixels within ten seconds
	for i := uint64(0); i < 10; i++ {
		raw := pixEvent(t, w.x, c, i+1, 20+i, t0+1000+int64(i)*1000, pixSet(uint32(i), 0, uint32(i)))
		_, _, _ = r.Ingest(c, raw)
	}
	wall := r.PixelWallOf(c)
	if wall.Counted != 1 || wall.Cells[0] != 0 {
		t.Fatalf("ten pixels in ten seconds count %d", wall.Counted)
	}
	// one after the interval counts; one 2 s later does not
	_, _, _ = r.Ingest(c, pixEvent(t, w.x, c, 11, 40, t0+62000, pixSet(5, 5, 5)))
	_, _, _ = r.Ingest(c, pixEvent(t, w.x, c, 12, 41, t0+64000, pixSet(6, 6, 6)))
	if got := r.PixelWallOf(c).Counted; got != 2 {
		t.Fatalf("after the interval: %d counted, want 2", got)
	}
	// a date before the last counted one never counts, however the chain is made
	_, _, _ = r.Ingest(c, pixEvent(t, w.x, c, 13, 42, t0, pixSet(7, 7, 7)))
	if got := r.PixelWallOf(c).Counted; got != 2 {
		t.Fatalf("a back-dated pixel counted: %d", got)
	}
	// others are not held by x's clock
	_, _, _ = r.Ingest(c, pixEvent(t, w.y, c, 1, 43, t0+2000, pixSet(8, 8, 8)))
	if got := r.PixelWallOf(c).Counted; got != 3 {
		t.Fatalf("another member's pixel: %d counted", got)
	}
	// an honest client waits: its own call refuses, and says when
	if _, _, err := w.lx.AppendPixelSettings(c, PixelSettings{Enabled: true, Width: 16, Height: 16, IntervalSecs: 60}); err == nil {
		t.Fatal("a member set up the wall")
	}
	ingest(t, w.lx, c, cfg)
	if _, _, err := w.lx.AppendPixel(c, 1, 1, 1); err != nil {
		t.Fatalf("the first pixel: %v", err)
	}
	if _, _, err := w.lx.AppendPixel(c, 2, 2, 2); !errors.Is(err, ErrPixelWait) {
		t.Fatalf("a second pixel at once: %v", err)
	}
	next := w.lx.PixelNextAt(c, w.x.id)
	if next < *w.clk+59000 || next > *w.clk+61000 {
		t.Fatalf("next at %d, clock %d", next, *w.clk)
	}
	*w.clk += 61000
	if _, _, err := w.lx.AppendPixel(c, 2, 2, 2); err != nil {
		t.Fatalf("after the interval: %v", err)
	}
}

// ---- limits of size and number --------------------------------------------------------------------------------------

func TestPixelsOutsideTheLimitsAreNotCounted(t *testing.T) {
	w := newWall(t)
	c := w.c
	r := w.reader(t)
	lam, sq := uint64(10), uint64(0)
	put := func(a account, ts int64, body []byte) {
		lam++
		sq++
		_, _, _ = r.Ingest(c, pixEvent(t, a, c, sq, lam, ts, body))
	}
	// no settings yet
	put(w.x, t0+1000, pixSet(1, 1, 1))
	if r.PixelWallOf(c).Counted != 0 {
		t.Fatal("a pixel counted before the wall was set up")
	}
	// settings out of their ranges are not taken
	for name, b := range map[string][]byte{
		"narrow": pixCfg(true, 7, 16, 60), "wide": pixCfg(true, 257, 16, 60), "short": pixCfg(true, 16, 7, 60), "tall": pixCfg(true, 16, 257, 60),
		"fast": pixCfg(true, 16, 16, 9), "slow": pixCfg(true, 16, 16, 86401),
		"neither": encodeBody(&PixelBody{}), "empty cfg": encodeBody(&PixelBody{Op: &PixelBody_Cfg{Cfg: &PixelCfg{}}}),
		"garbage": {0xff, 0xff, 0xff},
	} {
		_, _, _ = r.Ingest(c, pixEvent(t, w.f, c, uint64(1000+len(name)), 12, t0+500, b))
		if r.PixelWallOf(c).Configured {
			t.Fatalf("%s: the settings were taken", name)
		}
	}
	if _, _, err := w.lf.AppendPixelSettings(c, PixelSettings{Enabled: true, Width: 7, Height: 16, IntervalSecs: 60}); !errors.Is(err, ErrBadPixel) {
		t.Fatalf("an honest client writes narrow settings: %v", err)
	}
	cfg := pixEvent(t, w.f, c, 2, 13, t0+600, pixCfg(true, 16, 16, 60))
	ingest(t, r, c, cfg)
	if !r.PixelWallOf(c).Configured {
		t.Fatal("good settings were refused")
	}
	// a pixel out of the grid or of the palette
	put(w.x, t0+1000, pixSet(16, 0, 1))
	put(w.y, t0+1000, pixSet(0, 16, 1))
	put(w.z, t0+1000, pixSet(0, 0, 16))
	if got := r.PixelWallOf(c).Counted; got != 0 {
		t.Fatalf("pixels outside the limits counted: %d", got)
	}
	// the number: a member sends far more than the log keeps
	big := w.reader(t)
	ingest(t, big, c, cfg)
	stored := 0
	for i := 0; i < MaxPixelEvents+50; i++ {
		raw := pixEvent(t, w.y, c, uint64(i+1), uint64(20+i), t0+1000+int64(i), pixSet(uint32(i%16), uint32(i/16%16), uint32(i%16)))
		if _, _, err := big.Ingest(c, raw); err == nil {
			stored++
		} else if !errors.Is(err, ErrQuota) {
			t.Fatalf("event %d: %v", i, err)
		}
	}
	if stored != MaxPixelEvents {
		t.Fatalf("%d pixel records stored, the budget is %d", stored, MaxPixelEvents)
	}
	n := 0
	for _, raw := range big.Export(c, 64<<20) {
		if e, _, err := Decode(raw); err == nil && e.Kind == KindPixel {
			n++
		}
	}
	if n > MaxPixelEvents+1 {
		t.Fatalf("the log holds %d pixel events", n)
	}
	if big.PixelWallOf(c).Counted > MaxPixelCounted {
		t.Fatalf("more than %d pixels of one author count", MaxPixelCounted)
	}
}

// ---- who may ---------------------------------------------------------------------------------------------------------

func TestOnlyMembersWhoMayWriteAndManagersAreHeard(t *testing.T) {
	w := newWall(t)
	c := w.c
	r := w.reader(t)
	ingest(t, r, c, pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)))
	// someone who is not in the group: not counted, and not even kept
	if _, _, err := r.Ingest(c, pixEvent(t, w.outsider, c, 1, 20, t0+1000, pixSet(1, 1, 1))); err == nil {
		t.Fatal("an outsider's pixel was taken")
	}
	// a subscriber may read, not write
	_, _, _ = r.Ingest(c, pixEvent(t, w.s, c, 1, 21, t0+1000, pixSet(2, 2, 2)))
	// a member may not change the settings
	_, _, _ = r.Ingest(c, pixEvent(t, w.x, c, 1, 22, t0+1000, pixCfg(true, 64, 64, 10)))
	wall := r.PixelWallOf(c)
	if wall.Counted != 0 || wall.Settings.Width != 16 || wall.Settings.IntervalSecs != 60 {
		t.Fatalf("wall %+v", wall)
	}
	// a member's pixel counts, and the owner's settings win over a member's by their right, not by order
	ingest(t, r, c, pixEvent(t, w.y, c, 1, 23, t0+1000, pixSet(3, 3, 3)))
	if got := r.PixelWallOf(c).Counted; got != 1 {
		t.Fatalf("a member's pixel: %d", got)
	}
	// a member in a timeout is not heard
	to, _, err := w.lf.AppendTimeout(c, w.z.pub, (*w.clk/1000)+3600, 0)
	if err != nil {
		t.Fatalf("timeout: %v", err)
	}
	ingest(t, r, c, to)
	_, _, _ = r.Ingest(c, pixEvent(t, w.z, c, 1, 90, t0+2000, pixSet(4, 4, 4)))
	if got := r.PixelWallOf(c).Counted; got != 1 {
		t.Fatalf("a pixel in a timeout counted: %d", got)
	}
}

func TestAClosedGroupTakesNoNewPixels(t *testing.T) {
	w := newWall(t)
	c := w.c
	cfg, _, err := w.lf.AppendPixelSettings(c, PixelSettings{Enabled: true, Width: 16, Height: 16, IntervalSecs: 60})
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, w.lx, c, cfg)
	px, _, err := w.lx.AppendPixel(c, 1, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, w.lf, c, px)
	late := pixEvent(t, w.y, c, 1, 90, t0+3000, pixSet(9, 9, 9)) // y wrote before the close; the owner had not seen it
	closeRaw, _, err := w.lf.AppendClose(c)
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, w.lx, c, closeRaw)
	*w.clk += 120000
	if _, _, err := w.lx.AppendPixel(c, 2, 2, 2); !errors.Is(err, ErrClosed) {
		t.Fatalf("a member's pixel in a closed group: %v", err)
	}
	if _, _, err := w.lf.AppendPixelSettings(c, PixelSettings{Enabled: true, Width: 32, Height: 32, IntervalSecs: 60}); !errors.Is(err, ErrClosed) {
		t.Fatalf("settings of a closed group: %v", err)
	}
	// a pixel beyond the close vector arriving later, and one from a member the owner never heard of
	for _, l := range []*Log{w.lf, w.lx} {
		_, _, _ = l.Ingest(c, late)
		if got := l.PixelWallOf(c).Counted; got != 1 {
			t.Fatalf("a closed group counts %d pixels, want the 1 before the close", got)
		}
	}
}

// ---- not a message ---------------------------------------------------------------------------------------------------

func TestPixelsAreNeverInTheFeedTheUnreadCountOrTheLastMessage(t *testing.T) {
	w := newWall(t)
	c := w.c
	r := w.reader(t)
	var changes []*Change
	r.OnChange(func(ch Change) { cp := ch; changes = append(changes, &cp) })
	cfg := pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60))
	ingest(t, r, c, cfg)
	ingest(t, r, c, pixEvent(t, w.x, c, 1, 20, t0+1000, pixSet(1, 1, 1)))
	ingest(t, r, c, pixEvent(t, w.y, c, 1, 21, t0+1000, pixSet(2, 2, 2)))
	msgs, _, err := r.History(c, "", 50)
	if err != nil || len(msgs) != 0 {
		t.Fatalf("history %+v %v", msgs, err)
	}
	meta, _ := r.Meta(c)
	if meta.Unread != 0 || meta.UnreadAll() != 0 || meta.LastID != "" || meta.Mentions != 0 {
		t.Fatalf("meta %+v", meta)
	}
	if th := r.Threads(c, "", 100); len(th) != 0 {
		t.Fatalf("threads %+v", th)
	}
	var told bool
	for _, ch := range changes {
		if len(ch.Messages) != 0 {
			t.Fatalf("a pixel made a message in a change: %+v", ch.Messages)
		}
		told = told || ch.Pixels
	}
	if !told {
		t.Fatal("the change does not say the wall changed")
	}
	// and what travels is the record as it was, byte for byte (an old client forwards it the same)
	var raws [][]byte
	for _, raw := range r.Export(c, 1<<20) {
		if e, _, err := Decode(raw); err == nil && e.Kind == KindPixel {
			raws = append(raws, raw)
		}
	}
	if len(raws) != 3 || !bytes.Contains(bytes.Join(raws, nil), cfg) {
		t.Fatalf("%d pixel records exported", len(raws))
	}
	if !KnownKind(KindPixel) {
		t.Fatal("kind 11 is not known to this build")
	}
}

// ---- a pushed pixel is dated by the receiver's clock; history is not -----------------------------------------------

func TestAPushedPixelFarFromTheClockIsNotCounted(t *testing.T) {
	w := newWall(t)
	c := w.c
	r := w.reader(t)
	ingest(t, r, c, pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)))
	_, _, _ = r.Ingest(c, pixEvent(t, w.x, c, 1, 20, t0+20*60*1000, pixSet(1, 1, 1))) // 20 minutes ahead
	_, _, _ = r.Ingest(c, pixEvent(t, w.y, c, 1, 21, t0-20*60*1000, pixSet(2, 2, 2))) // 20 minutes behind
	if got := r.PixelWallOf(c).Counted; got != 0 {
		t.Fatalf("pixels far from the clock counted: %d", got)
	}
	// the same records in a history (sync, a group file) are old by nature
	h := w.reader(t)
	ingest(t, h, c, pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)))
	h.ImportHistory(c, [][]byte{
		pixEvent(t, w.x, c, 1, 20, t0-20*60*1000, pixSet(1, 1, 1)),
		pixEvent(t, w.y, c, 1, 21, t0-30*60*1000, pixSet(2, 2, 2)),
	})
	if got := h.PixelWallOf(c).Counted; got != 2 {
		t.Fatalf("a history of old pixels: %d counted, want 2", got)
	}
}

func TestTheWallSurvivesARebuildOfTheLog(t *testing.T) {
	w := newWall(t)
	c := w.c
	r := w.reader(t)
	ingest(t, r, c, pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)))
	ingest(t, r, c, pixEvent(t, w.x, c, 1, 20, t0+1000, pixSet(1, 1, 1)))
	ingest(t, r, c, pixEvent(t, w.y, c, 1, 21, t0+2000, pixSet(2, 2, 2)))
	want := viewOf(r, c)
	if want.Wall.Counted != 2 {
		t.Fatalf("wall %+v", want.Wall)
	}
	if _, err := r.rebuildForTest(c); err != nil {
		t.Fatal(err)
	}
	if got := viewOf(r, c); !reflect.DeepEqual(got, want) {
		t.Fatalf("a rebuild changed the wall: %+v", got.Wall)
	}
}

// A group that is forgotten and comes back is not still closed, and has none of its old pixels or files.
func TestForgettingAGroupForgetsItsCloseAndItsWall(t *testing.T) {
	w := newWall(t)
	c := w.c
	r := w.reader(t)
	ingest(t, r, c, pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)))
	px := pixEvent(t, w.x, c, 1, 20, t0+1000, pixSet(1, 1, 1))
	ingest(t, r, c, px)
	ingest(t, w.lf, c, pixEvent(t, w.f, c, 2, 10, t0, pixCfg(true, 16, 16, 60)), px) // the owner has seen it: it is in the vector
	closeRaw, _, err := w.lf.AppendClose(c)
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, r, c, closeRaw)
	if !r.Closed(c) || r.PixelWallOf(c).Counted != 1 {
		t.Fatal("the group was not closed with a pixel on its wall")
	}
	if err := r.Drop(c); err != nil {
		t.Fatal(err)
	}
	_ = r.Open(c)
	if r.Closed(c) {
		t.Fatal("a forgotten group is still closed")
	}
	if got := r.PixelWallOf(c); got.Counted != 0 || got.Configured {
		t.Fatalf("a forgotten group keeps its wall: %+v", got)
	}
}

// FuzzPixelBody: the body of a pixel record comes from any member. Reading it must not panic, and what is
// taken is inside the ranges.
func FuzzPixelBody(f *testing.F) {
	f.Add(pixSet(3, 4, 5))
	f.Add(pixCfg(true, 128, 128, 300))
	f.Add([]byte{})
	f.Add([]byte{0x0a, 0x00, 0x12, 0x00})
	f.Add([]byte{0xff, 0xff, 0xff, 0xff})
	f.Fuzz(func(t *testing.T, body []byte) {
		b, ok := decodePixel(body)
		if !ok {
			return
		}
		switch op := b.Op.(type) {
		case *PixelBody_Set:
			if op.Set.X >= PixelMaxSide || op.Set.Y >= PixelMaxSide || op.Set.Color >= PixelColors {
				t.Fatalf("a pixel outside its ranges was taken: %+v", op.Set)
			}
		case *PixelBody_Cfg:
			if !(PixelSettings{Width: int(op.Cfg.Width), Height: int(op.Cfg.Height), IntervalSecs: int(op.Cfg.IntervalSecs)}).valid() {
				t.Fatalf("settings outside their ranges were taken: %+v", op.Cfg)
			}
		default:
			t.Fatal("an operation that is neither was taken")
		}
		if len(body) > maxPixelBody {
			t.Fatalf("a body of %d bytes was taken", len(body))
		}
	})
}
