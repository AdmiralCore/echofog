package dice

import (
	"crypto/rand"
	"errors"
	"io"
	"slices"
	"time"
)

// The windows of dice.md section 5, all on the receiver's own clock.
const (
	CommitWindow   = 6 * time.Second
	CloseLatest    = 8 * time.Second // the opener sends close by now
	ExpireAfter    = 10 * time.Second
	RevealWindow   = 10 * time.Second
	RevealGrace    = 5 * time.Second
	SettleTime     = 3 * time.Second
	ForgetAfter    = 30 * time.Second
	EarlyKeep      = 60 * time.Second
	LeftOutShort   = 10 * time.Minute
	rerollWindow   = 60 * time.Second
	maxRolls       = 2
	maxStored      = 32
	maxEarly       = 16
	earlyPerSender = 4
	maxSeen        = 64
	maxFlags       = 64
)

// Errors of opening a roll (section 6.3): what the node tells its screen.
var (
	ErrTooMany    = errors.New("dice: too many people in the call")
	ErrUnderWay   = errors.New("dice: a roll is under way")
	ErrNotAllowed = errors.New("dice: this node does not take part")
	ErrSides      = errors.New("dice: a number of sides that is not a die")
)

// Host is what the engine asks of the node that runs it. The calls are made with the engine's lock not held by
// anyone else: a host MUST NOT call back into the engine from them.
type Host interface {
	// InCall: the account has announced itself in the call and has not left.
	InCall(id ID) bool
	// Fresh: by this node's own copy of the group log, the member joined less than 10 minutes ago, in a group
	// that was older than that when it joined (section 7.6).
	Fresh(id ID) bool
	// CallSize is the number of members in the call.
	CallSize() int
	// ImpairedSince: the node was itself in trouble since t (section 7.7): another network, asleep, short of sessions.
	ImpairedSince(t time.Time) bool
	// Send broadcasts a phase of a roll to the members of the call.
	Send(ev Event)
}

// Output is what the engine gives the screen (the event calldice of section 14).
type Output struct {
	Phase    string // open, commit, close, result, void, uncheckable, info
	Opener   ID
	Roll     RollID
	Sides    int
	Parts    []ID
	Value    int
	Verified bool
	Reroll   int
	Reason   string // void: noreveal, left, late, mismatch, equivocation, twoviews, expired; info: lateview
	AtFault  []ID
}

// Config configures an Engine.
type Config struct {
	Self ID
	Ctx  Ctx
	Host Host
	Rand io.Reader
	Out  func(Output)
}

// Engine is the state of the dice of one room's call. It is not safe for concurrent use: the app holds a lock
// around it.
type Engine struct {
	cfg    Config
	part   bool
	rolls  map[rollKey]*roll
	order  []rollKey // creation order, for deterministic walks
	early  map[rollKey]*early
	seen   map[rollKey]bool
	seenQ  []rollKey
	flags  map[ID]*flag
	flagQ  []ID
	voids  int       // void rolls in a row in this room
	voidAt time.Time // when the last one ended
}

type rollKey struct {
	O ID
	I RollID
}

type flag struct {
	until    time.Time // zero: until the call ends
	strikes  int
	provable bool
}

type early struct {
	first   time.Time
	commits map[ID]Event
	reveals map[ID]Event
	count   map[ID]int
}

type roll struct {
	k        rollKey
	n        int
	opened   time.Time
	mine     bool
	reroll   int
	secret   [32]byte
	haveSec  bool
	myH      [32]byte
	commits  map[ID][32]byte
	closeEv  *Event
	closed   bool
	closedAt time.Time
	parts    []Member
	partSet  map[ID]bool
	cannot   bool
	manifest [32]byte
	reveals  map[ID]Event
	sentOpen bool
	sentRev  bool
	sentCls  bool
	gone     map[ID]bool
	voided   bool
	reason   string
	atFault  []ID
	allIn    time.Time
	shown    bool
	ended    time.Time
	graced   bool
	noted    bool
}

// New builds the engine of a room's call.
func New(cfg Config) *Engine {
	if cfg.Rand == nil {
		cfg.Rand = rand.Reader
	}
	return &Engine{cfg: cfg, part: true, rolls: map[rollKey]*roll{}, early: map[rollKey]*early{},
		seen: map[rollKey]bool{}, flags: map[ID]*flag{}}
}

// SetParticipating says whether this node takes part in rolls (section 2): a switch the person or the state of
// the node turns off. A node that does not take part is a bystander.
func (e *Engine) SetParticipating(on bool) { e.part = on }

// LeftOut reports whether the node ignores the dice of an account now (section 7.2).
func (e *Engine) LeftOut(id ID, now time.Time) bool {
	f := e.flags[id]
	return f != nil && (f.until.IsZero() || now.Before(f.until))
}

func (e *Engine) flag(id ID, provable bool, r *roll, now time.Time) {
	if id == e.cfg.Self {
		return
	}
	if !provable && r != nil && e.cfg.Host.ImpairedSince(r.opened) {
		return // a node in trouble flags nobody for what it cannot prove (section 7.7)
	}
	f := e.flags[id]
	if f == nil {
		if len(e.flagQ) >= maxFlags {
			delete(e.flags, e.flagQ[0])
			e.flagQ = e.flagQ[1:]
		}
		f = &flag{}
		e.flags[id] = f
		e.flagQ = append(e.flagQ, id)
	}
	if provable {
		f.provable, f.until = true, time.Time{}
		return
	}
	f.strikes++
	if f.provable || f.strikes >= 2 {
		f.until = time.Time{}
		return
	}
	f.until = now.Add(LeftOutShort)
}

func (e *Engine) out(o Output) {
	if e.cfg.Out != nil {
		e.cfg.Out(o)
	}
}

func (e *Engine) remember(k rollKey) {
	if e.seen[k] {
		return
	}
	if len(e.seenQ) >= maxSeen {
		delete(e.seen, e.seenQ[0])
		e.seenQ = e.seenQ[1:]
	}
	e.seen[k] = true
	e.seenQ = append(e.seenQ, k)
}

func (e *Engine) underWay() (n int, byOpener func(ID) bool) {
	for _, r := range e.rolls {
		if r.ended.IsZero() {
			n++
		}
	}
	return n, func(o ID) bool {
		for _, r := range e.rolls {
			if r.ended.IsZero() && r.k.O == o {
				return true
			}
		}
		return false
	}
}

func (e *Engine) rerollNow(now time.Time) int {
	if e.voids > 0 && now.Sub(e.voidAt) <= rerollWindow {
		return e.voids
	}
	return 0
}

// Open starts a roll of n sides at this node (the opener). It sends the open and its own commit.
func (e *Engine) Open(n int, now time.Time) error {
	if !ValidSides(n) {
		return ErrSides
	}
	if !e.part || e.cfg.Host.Fresh(e.cfg.Self) {
		return ErrNotAllowed
	}
	if e.cfg.Host.CallSize() > MaxCallMembers {
		return ErrTooMany
	}
	cnt, by := e.underWay()
	if cnt >= maxRolls || by(e.cfg.Self) {
		return ErrUnderWay
	}
	var i RollID
	if _, err := io.ReadFull(e.cfg.Rand, i[:]); err != nil {
		return err
	}
	k := rollKey{e.cfg.Self, i}
	r := e.newRoll(k, n, now)
	r.mine = true
	e.cfg.Host.Send(Event{Ph: PhaseOpen, I: i, N: n})
	e.out(Output{Phase: "open", Opener: k.O, Roll: i, Sides: n, Reroll: r.reroll})
	e.commitSelf(r, now)
	e.advance(r, now)
	return nil
}

func (e *Engine) newRoll(k rollKey, n int, now time.Time) *roll {
	r := &roll{k: k, n: n, opened: now, commits: map[ID][32]byte{}, reveals: map[ID]Event{}, gone: map[ID]bool{},
		reroll: e.rerollNow(now)}
	e.rolls[k] = r
	e.order = append(e.order, k)
	e.remember(k)
	return r
}

// commitSelf makes this node's secret and commitment and sends the commit.
func (e *Engine) commitSelf(r *roll, now time.Time) {
	if r.haveSec || !e.part || e.cfg.Host.Fresh(e.cfg.Self) {
		return
	}
	if _, err := io.ReadFull(e.cfg.Rand, r.secret[:]); err != nil {
		return
	}
	r.haveSec = true
	r.myH = Commit(e.cfg.Ctx, r.k.O, r.k.I, r.n, e.cfg.Self, r.secret)
	r.commits[e.cfg.Self] = r.myH
	e.cfg.Host.Send(Event{Ph: PhaseCommit, O: r.k.O, I: r.k.I, H: r.myH})
}

// Handle takes one phase of a roll from an authenticated member, after the checks of call-events.md section 3.1
// (member, right, switch, rate) have passed. Every refusal here is silence.
func (e *Engine) Handle(from ID, ev Event, now time.Time) {
	if e.LeftOut(from, now) {
		return
	}
	switch ev.Ph {
	case PhaseOpen:
		e.onOpen(from, ev, now)
	case PhaseCommit:
		e.onCommit(from, ev, now)
	case PhaseClose:
		e.onClose(from, ev, now)
	case PhaseReveal:
		e.onReveal(from, ev, now)
	}
}

func (e *Engine) onOpen(from ID, ev Event, now time.Time) {
	k := rollKey{from, ev.I}
	if e.rolls[k] != nil || e.seen[k] && e.early[k] == nil {
		return
	}
	if eb := e.early[k]; eb != nil && now.Sub(eb.first) > EarlyKeep {
		e.remember(k)
		delete(e.early, k)
		return // an open held back past the early events of its own roll (section 5.1)
	}
	if e.cfg.Host.CallSize() > MaxCallMembers || e.cfg.Host.Fresh(from) {
		return
	}
	cnt, by := e.underWay()
	if cnt >= maxRolls || by(from) {
		return
	}
	r := e.newRoll(k, ev.N, now)
	e.out(Output{Phase: "open", Opener: from, Roll: ev.I, Sides: ev.N, Reroll: r.reroll})
	if eb := e.early[k]; eb != nil {
		delete(e.early, k)
		for _, id := range sortedIDs(eb.commits) {
			e.storeCommit(r, id, eb.commits[id].H, now)
		}
		for _, id := range sortedIDs(eb.reveals) {
			e.keepReveal(r, id, eb.reveals[id])
		}
	}
	e.commitSelf(r, now)
	e.advance(r, now)
}

func sortedIDs[V any](m map[ID]V) []ID {
	ids := make([]ID, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b ID) int { return slices.Compare(a[:], b[:]) })
	return ids
}

func (e *Engine) bufferEarly(k rollKey, from ID, ev Event, now time.Time) {
	if e.seen[k] && e.early[k] == nil {
		return // an old roll: nothing to keep
	}
	eb := e.early[k]
	if eb == nil {
		total := 0
		for _, b := range e.early {
			total += len(b.commits) + len(b.reveals)
		}
		if total >= 2*maxEarly {
			return
		}
		eb = &early{first: now, commits: map[ID]Event{}, reveals: map[ID]Event{}, count: map[ID]int{}}
		e.early[k] = eb
	}
	if eb.count[from] >= earlyPerSender {
		return
	}
	m := eb.commits
	if ev.Ph == PhaseReveal {
		m = eb.reveals
	}
	if _, dup := m[from]; dup || len(m) >= maxEarly {
		return
	}
	eb.count[from]++
	m[from] = ev
}

func (e *Engine) onCommit(from ID, ev Event, now time.Time) {
	k := rollKey{ev.O, ev.I}
	r := e.rolls[k]
	if r == nil {
		e.bufferEarly(k, from, ev, now)
		return
	}
	e.storeCommit(r, from, ev.H, now)
	e.advance(r, now)
}

func (e *Engine) storeCommit(r *roll, from ID, h [32]byte, now time.Time) {
	if !r.ended.IsZero() || e.cfg.Host.Fresh(from) {
		return // a fresh member's commit is not stored (section 5 item 1, 7.6)
	}
	if old, ok := r.commits[from]; ok {
		if old != h && from != e.cfg.Self {
			e.void(r, "equivocation", []ID{from}, true, now) // two different commits (section 7.3)
		}
		return
	}
	if len(r.commits) >= maxStored {
		return
	}
	if r.closed && !r.partSet[from] {
		return // no commit is accepted from a non-participant after close
	}
	r.commits[from] = h
}

func (e *Engine) onClose(from ID, ev Event, now time.Time) {
	r := e.rolls[rollKey{from, ev.I}]
	if r == nil {
		return
	}
	if r.closeEv != nil {
		if !closeEqual(*r.closeEv, ev) {
			e.void(r, "equivocation", []ID{from}, true, now)
			e.advance(r, now)
		}
		return
	}
	if !r.ended.IsZero() {
		return
	}
	cp := ev
	r.closeEv = &cp
	e.advance(r, now)
}

func closeEqual(a, b Event) bool {
	return slices.EqualFunc(a.P, b.P, func(x, y Prefix) bool { return x == y })
}

func (e *Engine) onReveal(from ID, ev Event, now time.Time) {
	k := rollKey{ev.O, ev.I}
	r := e.rolls[k]
	if r == nil {
		e.bufferEarly(k, from, ev, now)
		return
	}
	e.keepReveal(r, from, ev)
	e.advance(r, now)
}

func (e *Engine) keepReveal(r *roll, from ID, ev Event) {
	if _, dup := r.reveals[from]; dup || len(r.reveals) >= 2*MaxParticipants {
		return
	}
	r.reveals[from] = ev
}

// Gone tells the engine a member left the call or its session to this node ended (section 7.1).
func (e *Engine) Gone(id ID, now time.Time) {
	for _, k := range slices.Clone(e.order) {
		r := e.rolls[k]
		if r == nil || !r.ended.IsZero() {
			continue
		}
		r.gone[id] = true
		e.advance(r, now)
	}
}

// Clear drops every roll under way, as a moderator's switch does (section 6.4).
func (e *Engine) Clear() {
	e.rolls = map[rollKey]*roll{}
	e.order = nil
	e.early = map[rollKey]*early{}
}

// Tick runs the timers up to now.
func (e *Engine) Tick(now time.Time) {
	for k, eb := range e.early {
		if now.Sub(eb.first) > EarlyKeep {
			e.remember(k)
			delete(e.early, k)
		}
	}
	for _, k := range slices.Clone(e.order) {
		if r := e.rolls[k]; r != nil {
			e.advance(r, now)
		}
	}
}

// NextWake is the earliest time the engine needs a Tick.
func (e *Engine) NextWake() (time.Time, bool) {
	var best time.Time
	ok := false
	use := func(t time.Time) {
		if !ok || t.Before(best) {
			best, ok = t, true
		}
	}
	for _, eb := range e.early {
		use(eb.first.Add(EarlyKeep + time.Millisecond))
	}
	for _, r := range e.rolls {
		if !r.ended.IsZero() {
			if !r.graced {
				use(r.closedAt.Add(RevealWindow + RevealGrace))
			}
			use(r.ended.Add(ForgetAfter))
			continue
		}
		if !r.closed {
			use(r.opened.Add(CommitWindow))
			use(r.opened.Add(ExpireAfter))
		} else {
			use(r.closedAt.Add(RevealWindow))
			if !r.allIn.IsZero() {
				use(r.allIn.Add(SettleTime))
			}
		}
	}
	return best, ok
}

func (e *Engine) void(r *roll, reason string, at []ID, provable bool, now time.Time) {
	if r.voided || !r.ended.IsZero() {
		return
	}
	r.voided, r.reason, r.atFault = true, reason, at
	r.ended = now
	for _, id := range at {
		e.flag(id, provable, r, now)
	}
	e.voids++
	e.voidAt = now
	e.out(Output{Phase: "void", Opener: r.k.O, Roll: r.k.I, Sides: r.n, Parts: partIDs(r), Reason: reason, AtFault: at, Reroll: r.reroll})
}

func partIDs(r *roll) []ID {
	ids := make([]ID, len(r.parts))
	for i, m := range r.parts {
		ids[i] = m.ID
	}
	return ids
}

// advance re-evaluates a roll from the set of what it holds, in a fixed order, so that what it shows does not depend
// on the order the events arrived in.
func (e *Engine) advance(r *roll, now time.Time) {
	host := e.cfg.Host
	if !r.ended.IsZero() {
		e.afterEnd(r, now)
		return
	}
	// the opener closes after the commit window
	if r.mine && r.closeEv == nil && now.Sub(r.opened) >= CommitWindow {
		e.sendClose(r, now)
	}
	// expired: no close in time
	if !r.closed && r.closeEv == nil && now.Sub(r.opened) >= ExpireAfter {
		others := 0
		for id := range r.commits {
			if id != r.k.O {
				others++
			}
		}
		r.ended = now
		var at []ID
		if others > 0 && r.k.O != e.cfg.Self {
			at = []ID{r.k.O}
			e.flag(r.k.O, false, r, now)
		}
		e.out(Output{Phase: "void", Opener: r.k.O, Roll: r.k.I, Sides: r.n, Reason: "expired", AtFault: at, Reroll: r.reroll})
		return
	}
	if !r.closed && r.closeEv != nil && now.Sub(r.opened) >= CommitWindow {
		e.acceptClose(r, now)
		if !r.ended.IsZero() {
			return
		}
	}
	if !r.closed {
		return
	}
	// reveals: in the order of the node IDs
	for _, id := range sortedIDs(r.reveals) {
		ev := r.reveals[id]
		if !r.partSet[id] {
			if host.Fresh(id) {
				continue // a fresh member's reveal is ignored (section 7.5)
			}
			if _, held := r.commits[id]; !held {
				continue
			}
			if r.shown {
				if !r.noted {
					r.noted = true
					e.out(Output{Phase: "info", Opener: r.k.O, Roll: r.k.I, Sides: r.n, Reason: "lateview"})
				}
				continue
			}
			if Commit(e.cfg.Ctx, r.k.O, r.k.I, r.n, id, ev.S) != r.commits[id] {
				continue // does not open what it promised: not a participant's reveal, nobody's evidence
			}
			e.void(r, "twoviews", []ID{r.k.O, id}, false, now)
			return
		}
		if Commit(e.cfg.Ctx, r.k.O, r.k.I, r.n, id, ev.S) != r.commits[id] {
			e.void(r, "mismatch", []ID{id}, true, now)
			return
		}
	}
	// a participant that left before it revealed
	for _, m := range r.parts {
		if r.gone[m.ID] && m.ID != e.cfg.Self {
			if _, ok := r.reveals[m.ID]; !ok {
				e.void(r, "left", []ID{m.ID}, false, now)
				return
			}
		}
	}
	if r.cannot {
		return
	}
	// every participant has revealed
	all := true
	for _, m := range r.parts {
		if m.ID == e.cfg.Self && r.haveSec {
			continue
		}
		if _, ok := r.reveals[m.ID]; !ok {
			all = false
		}
	}
	if all {
		for _, m := range r.parts {
			if ev, ok := r.reveals[m.ID]; ok && !ev.NM && ev.M != r.manifest {
				e.void(r, "equivocation", nil, false, now)
				return
			}
		}
		if r.allIn.IsZero() {
			r.allIn = now
		}
		if now.Sub(r.allIn) >= SettleTime && !host.ImpairedSince(r.opened) {
			secrets := make([][32]byte, len(r.parts))
			for i, m := range r.parts {
				if m.ID == e.cfg.Self && r.haveSec {
					secrets[i] = r.secret
				} else {
					secrets[i] = r.reveals[m.ID].S
				}
			}
			seed := Seed(r.manifest, secrets)
			r.shown = true
			r.ended = now
			e.voids = 0
			e.out(Output{Phase: "result", Opener: r.k.O, Roll: r.k.I, Sides: r.n, Parts: partIDs(r),
				Value: Value(seed, r.n), Verified: true, Reroll: r.reroll})
		} else if now.Sub(r.allIn) >= SettleTime {
			r.ended = now
			e.out(Output{Phase: "uncheckable", Opener: r.k.O, Roll: r.k.I, Sides: r.n, Parts: partIDs(r)})
		}
		return
	}
	// the reveal window
	if now.Sub(r.closedAt) >= RevealWindow {
		var missing []ID
		for _, m := range r.parts {
			if _, ok := r.reveals[m.ID]; !ok && !(m.ID == e.cfg.Self && r.haveSec) {
				missing = append(missing, m.ID)
			}
		}
		r.voided, r.reason, r.atFault = true, "noreveal", missing
		r.ended = now
		e.voids++
		e.voidAt = now
		if e.cfg.Host.ImpairedSince(r.opened) {
			// the node was itself in trouble in this roll (section 7.7): it cannot say whose fault it was, and it names nobody
			e.out(Output{Phase: "uncheckable", Opener: r.k.O, Roll: r.k.I, Sides: r.n, Parts: partIDs(r)})
		} else {
			e.out(Output{Phase: "void", Opener: r.k.O, Roll: r.k.I, Sides: r.n, Parts: partIDs(r), Reason: "noreveal", AtFault: missing, Reroll: r.reroll})
		}
		e.afterEnd(r, now) // a late tick: the grace may be over already
	}
}

// afterEnd settles what is left of an ended roll: the flag for a reveal that never came, after the grace.
func (e *Engine) afterEnd(r *roll, now time.Time) {
	if r.voided && r.reason == "noreveal" && !r.graced && now.Sub(r.closedAt) >= RevealWindow+RevealGrace {
		r.graced = true
		for _, id := range r.atFault {
			if _, ok := r.reveals[id]; !ok {
				e.flag(id, false, r, now)
			}
		}
	}
	// a late reveal of a shown result, or a stray after it: information only
	for _, id := range sortedIDs(r.reveals) {
		if r.shown && !r.partSet[id] && !r.noted {
			if _, held := r.commits[id]; held && !e.cfg.Host.Fresh(id) {
				r.noted = true
				e.out(Output{Phase: "info", Opener: r.k.O, Roll: r.k.I, Sides: r.n, Reason: "lateview"})
			}
		}
	}
	if now.Sub(r.ended) >= ForgetAfter && (r.graced || !(r.voided && r.reason == "noreveal")) {
		delete(e.rolls, r.k)
		e.order = slices.DeleteFunc(e.order, func(k rollKey) bool { return k == r.k })
	}
}

// sendClose is the opener's close: those it holds a commit from, who are in the call, not left out and not fresh.
func (e *Engine) sendClose(r *roll, now time.Time) {
	var ps []Prefix
	for _, id := range sortedIDs(r.commits) {
		if len(ps) >= MaxParticipants {
			break
		}
		if id != e.cfg.Self && (!e.cfg.Host.InCall(id) || e.LeftOut(id, now) || e.cfg.Host.Fresh(id)) {
			continue
		}
		ps = append(ps, id.Prefix())
	}
	if len(ps) < MinParticipants || !slices.Contains(ps, e.cfg.Self.Prefix()) {
		return // a roll of one is never a result: it expires without blame
	}
	r.sentCls = true
	ev := Event{Ph: PhaseClose, I: r.k.I, P: ps}
	e.cfg.Host.Send(ev)
	r.closeEv = &ev
}

// acceptClose resolves the participants of a close against the commits held, and reveals.
func (e *Engine) acceptClose(r *roll, now time.Time) {
	host := e.cfg.Host
	ev := *r.closeEv
	if !slices.Contains(ev.P, r.k.O.Prefix()) {
		r.closeEv = nil // the opener must be one of them: dropped
		return
	}
	r.closed, r.closedAt = true, now
	r.partSet = map[ID]bool{}
	var ms []Member
	for _, p := range ev.P {
		var found []ID
		for id := range r.commits {
			if id.Prefix() == p {
				found = append(found, id)
			}
		}
		if len(found) != 1 {
			r.cannot = true
			continue
		}
		ms = append(ms, Member{ID: found[0], H: r.commits[found[0]]})
		r.partSet[found[0]] = true
	}
	SortMembers(ms)
	r.parts = ms
	if !r.cannot {
		r.manifest = Manifest(e.cfg.Ctx, r.k.O, r.k.I, r.n, ms)
	}
	e.out(Output{Phase: "close", Opener: r.k.O, Roll: r.k.I, Sides: r.n, Parts: partIDs(r), Reroll: r.reroll})
	// a listed participant that is not in the call: void
	for _, m := range ms {
		if m.ID != e.cfg.Self && !host.InCall(m.ID) {
			e.void(r, "left", []ID{m.ID}, false, now)
			return
		}
	}
	// reveal, with an empty m when the manifest cannot be built
	if r.partSet[e.cfg.Self] && r.haveSec && !r.sentRev {
		r.sentRev = true
		rv := Event{Ph: PhaseReveal, O: r.k.O, I: r.k.I, S: r.secret, M: r.manifest, NM: r.cannot}
		host.Send(rv)
	}
	if r.cannot {
		r.ended = now
		e.out(Output{Phase: "uncheckable", Opener: r.k.O, Roll: r.k.I, Sides: r.n})
	}
}
