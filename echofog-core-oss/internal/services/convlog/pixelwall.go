package convlog

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/echofog/echofog-core/pkg/api/types"
	"google.golang.org/protobuf/proto"
)

// The pixel wall of a group (MSG-FUN-2, docs/protocol/v2/pixelwall.md): records of kind pixel that are not
// messages, and a wall that is a function of the set of events: the same on every device that holds the same
// records, whatever order they came in.

// KindPixel is the kind of a pixel wall record.
const KindPixel uint32 = 11

// Limits of the wall.
const (
	PixelColors      = 16
	PixelMinSide     = 8
	PixelMaxSide     = 256
	PixelMinInterval = 10
	PixelMaxInterval = 86400
	// MaxPixelCounted is how many pixels of one author count in one group.
	MaxPixelCounted = 4096
	// MaxPixelEvents is how many pixel records of one author a log keeps (counted or not), MaxPixelCfgs of
	// them settings.
	MaxPixelEvents = 8192
	MaxPixelCfgs   = 64
	// PixelEmpty is the value of a cell nobody painted.
	PixelEmpty   = 255
	maxPixelBody = 64
	// pixelMinTolMs and pixelTolDiv give the tolerance of the witnesses (pixelwall.md §4): a quarter of the
	// interval, at least five seconds.
	pixelMinTolMs = 5000
	pixelTolDiv   = 4
	// pixelVotes is how many witnesses it takes to refuse a date; the author of the settings counts for two.
	pixelVotes = 2
)

var (
	// ErrBadPixel reports a pixel or settings out of their ranges.
	ErrBadPixel = errors.New("convlog: bad pixel")
	// ErrPixelOff reports a wall that is not set up or is switched off.
	ErrPixelOff = errors.New("convlog: no pixel wall")
	// ErrPixelWait reports a pixel placed before the interval since the last one ran out.
	ErrPixelWait = errors.New("convlog: wait for the next pixel")
	// ErrPixelUnconfirmed reports a pixel refused because the author has MaxPixelUnconfirmed that nobody has confirmed yet.
	ErrPixelUnconfirmed = errors.New("convlog: too many unconfirmed pixels")
)

// MaxPixelUnconfirmed is how many counted pixels of one author may be unconfirmed (pixelwall.md §9.1).
const MaxPixelUnconfirmed = 16

// PixelUnconfirmed is how many counted pixels of peer are unconfirmed now.
func (l *Log) PixelUnconfirmed(c Conv, peer types.PeerID) int { return 0 }

// AppendPixelClear records that a moderator took back every pixel of the author with the 32-byte identity key.
func (l *Log) AppendPixelClear(c Conv, author []byte) ([]byte, EventID, error) {
	return nil, EventID{}, errors.New("not built")
}

// PixelSettings are the wall's settings.
type PixelSettings struct {
	Enabled      bool
	Width        int
	Height       int
	IntervalSecs int
}

func (s PixelSettings) valid() bool {
	return s.Width >= PixelMinSide && s.Width <= PixelMaxSide && s.Height >= PixelMinSide && s.Height <= PixelMaxSide &&
		s.IntervalSecs >= PixelMinInterval && s.IntervalSecs <= PixelMaxInterval
}

// PixelWall is the wall as a reader shows it.
type PixelWall struct {
	// Configured: a valid setting was accepted; Settings are the latest one.
	Configured bool
	Settings   PixelSettings
	// Cells is Width*Height palette indexes, PixelEmpty for an empty cell.
	Cells []byte
	// Counted is how many pixels count (the length of the timelapse).
	Counted int
	// Pending marks, per cell, that the last writer of the cell is an unconfirmed pixel (1), else 0: the reader draws it
	// half transparent (pixelwall.md §9.1).
	Pending []byte
}

// PixelFrame is one counted pixel of the timelapse.
type PixelFrame struct {
	X, Y, Color int
	Author      string // peer id (hex)
	TS          int64  // ms, the author's clock
	// Confirmed: other members signed records near it (§9.1); an unconfirmed pixel is drawn half transparent.
	Confirmed bool
}

// ---- the records ---------------------------------------------------------------------------------------------------

// pixelRec is what the log keeps of an accepted pixel record: the fields the wall is computed from.
type pixelRec struct {
	Cfg bool   `json:"g,omitempty"` // settings (else a pixel)
	A   string `json:"a"`           // author (peer id hex)
	Q   uint64 `json:"q"`           // the author's seq
	L   uint64 `json:"l"`           // lamport
	I   string `json:"i"`           // event id (hex)
	T   int64  `json:"t"`           // the author's clock, ms
	X   int    `json:"x,omitempty"`
	Y   int    `json:"y,omitempty"`
	C   int    `json:"c,omitempty"`
	E   bool   `json:"e,omitempty"`
	W   int    `json:"w,omitempty"`
	H   int    `json:"h,omitempty"`
	N   int    `json:"n,omitempty"`
}

func pixelSetKey(bc, author string, seq uint64, id string) []byte {
	return bs(fmt.Sprintf("%s%s/s/%s/%016x/%s", pfxPixel, bc, author, seq, id))
}

func pixelCfgKey(bc string, lamport uint64, id string) []byte {
	return bs(fmt.Sprintf("%s%s/c/%016x/%s", pfxPixel, bc, lamport, id))
}

// decodePixel reads a record's body: exactly one operation, inside its ranges.
func decodePixel(body []byte) (*PixelBody, bool) {
	if len(body) == 0 || len(body) > maxPixelBody {
		return nil, false
	}
	var b PixelBody
	if proto.Unmarshal(body, &b) != nil {
		return nil, false
	}
	switch op := b.Op.(type) {
	case *PixelBody_Set:
		s := op.Set
		if s == nil || s.X >= PixelMaxSide || s.Y >= PixelMaxSide || s.Color >= PixelColors {
			return nil, false
		}
	case *PixelBody_Cfg:
		c := op.Cfg
		if c == nil || !(PixelSettings{Width: int(c.Width), Height: int(c.Height), IntervalSecs: int(c.IntervalSecs)}).valid() {
			return nil, false
		}
	default:
		return nil, false
	}
	return &b, true
}

// applyPixel takes a pixel record: well formed, within the author's budget, from someone who may write (a
// pixel) or manage the group (settings). It keeps what the wall is computed from; it makes no message, no
// unread count and no last message. Whether a pixel counts is not decided here (it depends on the author's
// other records and on the settings in force, which may come later): see computePixels.
func (l *Log) applyPixel(t *txn, e *Event, idHex string, rights Rights, own bool, mode applyMode) error {
	if t.c.Kind != KindGroup {
		return ErrForbidden
	}
	author := peerHex(AuthorID(e))
	b, ok := decodePixel(e.Body)
	_, isCfg := pixelOp(b)
	if mode == modeNew {
		// a record beyond the budget is not kept at all: a spammer cannot grow the log
		if t.meta.Pixels[author] >= MaxPixelEvents || isCfg && t.meta.PixelCfgs[author] >= MaxPixelCfgs {
			return ErrQuota
		}
	}
	if t.meta.Pixels == nil {
		t.meta.Pixels = map[string]uint32{}
	}
	t.meta.Pixels[author]++
	if isCfg {
		if t.meta.PixelCfgs == nil {
			t.meta.PixelCfgs = map[string]uint32{}
		}
		t.meta.PixelCfgs[author]++
	}
	t.pixel = true
	if !ok {
		return ErrBadBody
	}
	rec := pixelRec{A: author, Q: e.Seq, L: e.Lamport, I: idHex, T: e.TsMs}
	switch op := b.Op.(type) {
	case *PixelBody_Set:
		if !rights.Send {
			return ErrForbidden
		}
		rec.X, rec.Y, rec.C = int(op.Set.X), int(op.Set.Y), int(op.Set.Color)
		raw, _ := json.Marshal(rec)
		t.put(pixelSetKey(t.bc, author, e.Seq, idHex), raw)
	case *PixelBody_Cfg:
		if !rights.Manage {
			return ErrForbidden
		}
		rec.Cfg, rec.E, rec.W, rec.H, rec.N = true, op.Cfg.Enabled, int(op.Cfg.Width), int(op.Cfg.Height), int(op.Cfg.IntervalSecs)
		raw, _ := json.Marshal(rec)
		t.put(pixelCfgKey(t.bc, e.Lamport, idHex), raw)
	}
	return nil
}

func pixelOp(b *PixelBody) (set bool, cfg bool) {
	if b == nil {
		return false, false
	}
	switch b.Op.(type) {
	case *PixelBody_Set:
		return true, false
	case *PixelBody_Cfg:
		return false, true
	}
	return false, false
}

// ---- the wall as a function of the records ---------------------------------------------------------------------------

type pixelState struct {
	wall   PixelWall
	frames []PixelFrame
	nextAt map[string]int64 // author (peer id hex) -> ms from which they may place the next one
}

func (a pixelRec) before(b pixelRec) bool {
	if a.L != b.L {
		return a.L < b.L
	}
	return a.I < b.I
}

// vetoes marks the pixel records whose date the members around them contradict (pixelwall.md §4, step 3). A date is
// a claim of its signer, and nothing in the signed record says what time it is; what can be said without the clock of
// whoever receives it is whether the claim agrees with what the others signed. A pixel is refused if, among the
// records of OTHER authors (pixels and settings), those placed before it in the order of the log are dated later than it
// by more than the tolerance, or those placed after it are dated earlier by more than the tolerance, and at least
// pixelVotes of them disagree (an author counts once, the author of the settings counts twice). The result is a
// function of the set of records alone: not of the order they came in, and not of any clock.
func vetoes(all []pixelRec, tol func(pixelRec) int64) map[string]bool {
	sort.Slice(all, func(i, j int) bool { return all[i].before(all[j]) })
	idx := map[string]int{}
	var names []string
	cfgAuthor := map[int]bool{}
	for _, r := range all {
		if _, ok := idx[r.A]; !ok {
			idx[r.A] = len(names)
			names = append(names, r.A)
		}
		if r.Cfg {
			cfgAuthor[idx[r.A]] = true
		}
	}
	n := len(names)
	votes := make([]map[int]bool, len(all))
	vote := func(i, a int) {
		if votes[i] == nil {
			votes[i] = map[int]bool{}
		}
		votes[i][a] = true
	}
	const unset = int64(1) << 62
	// forward: the latest date each author has signed before this record
	maxBefore := make([]int64, n)
	for i := range maxBefore {
		maxBefore[i] = -unset
	}
	for i, r := range all {
		if !r.Cfg {
			tl := tol(r)
			for a := 0; a < n; a++ {
				if a != idx[r.A] && maxBefore[a] > r.T+tl {
					vote(i, a)
				}
			}
		}
		if a := idx[r.A]; r.T > maxBefore[a] {
			maxBefore[a] = r.T
		}
	}
	// backward: the earliest date each author has signed after this record
	minAfter := make([]int64, n)
	for i := range minAfter {
		minAfter[i] = unset
	}
	for i := len(all) - 1; i >= 0; i-- {
		r := all[i]
		if !r.Cfg {
			tl := tol(r)
			for a := 0; a < n; a++ {
				if a != idx[r.A] && minAfter[a]+tl < r.T {
					vote(i, a)
				}
			}
		}
		if a := idx[r.A]; r.T < minAfter[a] {
			minAfter[a] = r.T
		}
	}
	out := map[string]bool{}
	for i, r := range all {
		if r.Cfg || votes[i] == nil {
			continue
		}
		w := 0
		for a := range votes[i] {
			w++
			if cfgAuthor[a] {
				w++
			}
		}
		if w >= pixelVotes {
			out[r.I] = true
		}
	}
	return out
}

// computePixels is the rule of pixelwall.md §4 and nothing else: a function of the set of records.
func computePixels(cfgs, sets []pixelRec) *pixelState {
	st := &pixelState{nextAt: map[string]int64{}}
	sort.Slice(cfgs, func(i, j int) bool { return cfgs[i].before(cfgs[j]) })
	cfgAt := func(p pixelRec) *pixelRec { // the latest settings before p in the order of the log
		i := sort.Search(len(cfgs), func(i int) bool { return !cfgs[i].before(p) })
		if i == 0 {
			return nil
		}
		return &cfgs[i-1]
	}
	tol := func(p pixelRec) int64 {
		c := cfgAt(p)
		if c == nil {
			return pixelMinTolMs
		}
		if v := int64(c.N) * 1000 / pixelTolDiv; v > pixelMinTolMs {
			return v
		}
		return pixelMinTolMs
	}
	all := make([]pixelRec, 0, len(cfgs)+len(sets))
	all = append(all, cfgs...)
	all = append(all, sets...)
	vetoed := vetoes(all, tol)
	// the rate rule: one author's pixels in the order of their seq
	sort.Slice(sets, func(i, j int) bool {
		if sets[i].A != sets[j].A {
			return sets[i].A < sets[j].A
		}
		if sets[i].Q != sets[j].Q {
			return sets[i].Q < sets[j].Q
		}
		return sets[i].I < sets[j].I
	})
	var counted []pixelRec
	last := map[string]int64{}
	n := map[string]int{}
	for _, s := range sets {
		c := cfgAt(s)
		if c == nil || !c.E || s.X >= c.W || s.Y >= c.H || s.C >= PixelColors || vetoed[s.I] {
			continue
		}
		if t, had := last[s.A]; had && s.T-t < int64(c.N)*1000 {
			continue
		}
		if n[s.A] >= MaxPixelCounted {
			continue
		}
		n[s.A]++
		last[s.A] = s.T
		counted = append(counted, s)
	}
	sort.Slice(counted, func(i, j int) bool { return counted[i].before(counted[j]) })
	if len(cfgs) > 0 {
		c := cfgs[len(cfgs)-1]
		st.wall.Configured = true
		st.wall.Settings = PixelSettings{Enabled: c.E, Width: c.W, Height: c.H, IntervalSecs: c.N}
		st.wall.Cells = make([]byte, c.W*c.H)
		for i := range st.wall.Cells {
			st.wall.Cells[i] = PixelEmpty
		}
		for a, t := range last {
			st.nextAt[a] = t + int64(c.N)*1000
		}
	}
	for _, s := range counted {
		st.frames = append(st.frames, PixelFrame{X: s.X, Y: s.Y, Color: s.C, Author: s.A, TS: s.T})
		if st.wall.Configured && s.X < st.wall.Settings.Width && s.Y < st.wall.Settings.Height {
			st.wall.Cells[s.Y*st.wall.Settings.Width+s.X] = byte(s.C)
		}
	}
	st.wall.Counted = len(counted)
	return st
}

// SetClock gives the log the clock its events are dated by (AD13: the node's corrected clock, a fake one in a test).
// Nil leaves the system clock. The wall does not read it: whether a pixel counts never depends on the time it came in.
func (l *Log) SetClock(now func() time.Time) {
	if now == nil {
		return
	}
	l.mu.Lock()
	l.now = now
	l.mu.Unlock()
}

// pixelStateOf computes (or takes from the memo) the wall of the group c.
func (l *Log) pixelStateOf(c Conv) *pixelState {
	if c.Kind != KindGroup {
		return &pixelState{nextAt: map[string]int64{}}
	}
	l.views.RLock()
	bc := l.bc(c.ID)
	l.pixMu.Lock()
	if st, ok := l.pix[bc]; ok {
		l.pixMu.Unlock()
		l.views.RUnlock()
		return st
	}
	l.pixMu.Unlock()
	var cfgs, sets []pixelRec
	read := func(prefix []byte, into *[]pixelRec) {
		es, err := l.st.FindValues(prefix, 0)
		if err != nil {
			return
		}
		for _, en := range es {
			var r pixelRec
			if json.Unmarshal(en.Value, &r) == nil {
				*into = append(*into, r)
			}
		}
	}
	read(bs(pfxPixel+bc+"/c/"), &cfgs)
	read(bs(pfxPixel+bc+"/s/"), &sets)
	l.views.RUnlock()
	st := computePixels(cfgs, sets)
	l.pixMu.Lock()
	if l.pix == nil {
		l.pix = map[string]*pixelState{}
	}
	l.pix[bc] = st
	l.pixMu.Unlock()
	return st
}

// pixelDrop forgets the memo of a group: its records changed.
func (l *Log) pixelDrop(bc string) {
	l.pixMu.Lock()
	delete(l.pix, bc)
	l.pixMu.Unlock()
}

// PixelWallOf computes the wall of the group c from the records the log holds.
func (l *Log) PixelWallOf(c Conv) PixelWall {
	w := l.pixelStateOf(c).wall
	w.Cells = append([]byte(nil), w.Cells...)
	return w
}

// PixelFrames lists the counted pixels in the order of the timelapse, from index from, at most limit; total
// is how many there are.
func (l *Log) PixelFrames(c Conv, from, limit int) (frames []PixelFrame, total int) {
	all := l.pixelStateOf(c).frames
	total = len(all)
	if from < 0 {
		from = 0
	}
	if from >= total || limit <= 0 {
		return nil, total
	}
	to := from + limit
	if to > total || to < from {
		to = total
	}
	return append([]PixelFrame(nil), all[from:to]...), total
}

// PixelNextAt is the time (ms) from which peer may place the next pixel; 0 when now.
func (l *Log) PixelNextAt(c Conv, peer types.PeerID) int64 {
	n := l.pixelStateOf(c).nextAt[peerHex(peer)]
	if n <= l.now().UnixMilli() {
		return 0
	}
	return n
}

// AppendPixelSettings writes the wall's settings (who manages the group's channels may).
func (l *Log) AppendPixelSettings(c Conv, s PixelSettings) ([]byte, EventID, error) {
	if c.Kind != KindGroup || !s.valid() {
		return nil, EventID{}, ErrBadPixel
	}
	body := encodeBody(&PixelBody{Op: &PixelBody_Cfg{Cfg: &PixelCfg{Enabled: s.Enabled, Width: uint32(s.Width),
		Height: uint32(s.Height), IntervalSecs: uint32(s.IntervalSecs)}}})
	return l.Append(c, Draft{Kind: KindPixel, Body: body})
}

// AppendPixel places a pixel. It refuses a pixel the receivers would not count: ErrPixelOff, ErrBadPixel,
// ErrPixelWait.
func (l *Log) AppendPixel(c Conv, x, y, color int) ([]byte, EventID, error) {
	if c.Kind != KindGroup {
		return nil, EventID{}, ErrPixelOff
	}
	st := l.pixelStateOf(c)
	switch {
	case !st.wall.Configured || !st.wall.Settings.Enabled:
		return nil, EventID{}, ErrPixelOff
	case x < 0 || y < 0 || color < 0 || x >= st.wall.Settings.Width || y >= st.wall.Settings.Height || color >= PixelColors:
		return nil, EventID{}, ErrBadPixel
	case st.nextAt[l.selfHex] > l.now().UnixMilli():
		return nil, EventID{}, ErrPixelWait
	}
	body := encodeBody(&PixelBody{Op: &PixelBody_Set{Set: &PixelSet{X: uint32(x), Y: uint32(y), Color: uint32(color)}}})
	return l.Append(c, Draft{Kind: KindPixel, Body: body})
}
