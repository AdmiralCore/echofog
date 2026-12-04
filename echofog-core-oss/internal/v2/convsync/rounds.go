package convsync

import (
	"context"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
)

// The comparisons of the spaces: at the start, after the computer slept, when a space is opened and
// every RoundEvery, whether the window is shown or not. A round compares each space with a few
// members, those who answered last first. By the clock only members who are seen in the network are
// asked: whoever was away catches up by itself when it is back, and nothing is piled into its queue
// meanwhile. Every QuietEvery those seen within QuietSeen are asked too. One request to a member
// waits for an answer at a time, and any letter of it in the space ends the waiting; opening a space,
// the start and a wake from sleep start the pauses again.
const (
	// RoundEvery is the time between two rounds over the spaces.
	RoundEvery = 10 * time.Minute
	// RoundPeers is how many members of a space one round compares with.
	RoundPeers = 3
	// DailyAsks is how many requests for a comparison of one space a node writes into queues in a day;
	// past them only opening the space asks.
	DailyAsks = 150
	// PageWait is how long after the last page of a comparison the rest is asked for once more: a
	// page in a mailbox can be lost, and the one who asked cannot tell the last page from the others.
	PageWait = 2 * time.Minute

	roundStart = 5 * time.Second
	roundTick  = 30 * time.Second
	// sleptAfter is the gap between two ticks that says the computer slept.
	sleptAfter = 2 * time.Minute
	// openGap is the least time between two comparisons that opening one space starts.
	openGap = 3 * time.Minute
	// SeenFor is how long after a letter of a member was stored in our queue the member counts as in
	// the network: only such a member, or one with a session, is asked by the clock. It spans two
	// rounds, so that a round and its answers keep the next one going.
	SeenFor = 2*RoundEvery + time.Minute
	// AnswerWait is how long a request for a comparison waits for an answer; no other one goes to the
	// member in that space meanwhile.
	AnswerWait = time.Hour
	// QuietEvery is the time between the rounds that also ask the members seen within QuietSeen, so
	// that a space nobody writes to is still compared.
	QuietEvery = 6 * time.Hour
	QuietSeen  = 24 * time.Hour
	// ClockSkew is how far the clock of an anchor, by which a letter was stored, may be from ours.
	ClockSkew = 10 * time.Minute
	// silentAfter is how many rounds a member may leave unanswered before others go first.
	silentAfter   = 2
	letterTimeout = 30 * time.Second
	maxRoundPeers = 4096
)

type peerKey struct {
	conv convlog.ConvID
	pub  [32]byte
}

type peerRound struct {
	answered, asked time.Time
	silent          int // requests without an answer since the last one
}

type pageWait struct {
	c   convlog.Conv
	pub [32]byte
	at  time.Time
}

// roundState is guarded by Engine.mu.
type roundState struct {
	running         bool
	run             uint64 // which Start the ticks belong to
	ticked, rounded time.Time
	quieted         time.Time // the last round that asked those seen within QuietSeen
	peers           map[peerKey]*peerRound
	pages           map[convlog.ConvID]pageWait
	opened          map[convlog.ConvID]time.Time
	seen            map[[32]byte]time.Time // the last letter of a member stored in our queue
}

func newRoundState() roundState {
	return roundState{peers: map[peerKey]*peerRound{}, pages: map[convlog.ConvID]pageWait{}, opened: map[convlog.ConvID]time.Time{}, seen: map[[32]byte]time.Time{}}
}

func unixTime(s uint64) time.Time { return time.Unix(int64(s), 0) }

// clock is the time by the wall: the time the computer slept counts.
func (e *Engine) clock() time.Time { return e.now().Round(0) }

// Start begins the rounds of comparisons.
func (e *Engine) Start() {
	e.mu.Lock()
	if e.rounds.running {
		e.mu.Unlock()
		return
	}
	e.rounds.running, e.rounds.ticked, e.rounds.rounded = true, time.Time{}, time.Time{}
	e.rounds.run++
	run := e.rounds.run
	e.mu.Unlock()
	e.after(roundStart, func() { e.roundTick(run) })
}

// Stop ends them.
func (e *Engine) Stop() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.rounds.running = false
}

func (e *Engine) roundTick(run uint64) {
	now := e.clock()
	e.mu.Lock()
	r := &e.rounds
	if !r.running || r.run != run {
		e.mu.Unlock()
		return
	}
	// at the start and after a sleep this node is the one that was away: it asks whoever there is
	back := r.rounded.IsZero() || now.Sub(r.ticked) > sleptAfter
	due := back || now.Sub(r.rounded) >= RoundEvery
	kind := roundClock
	switch {
	case back:
		kind, r.quieted = roundBack, now
	case due && now.Sub(r.quieted) >= QuietEvery:
		kind, r.quieted = roundQuiet, now
	}
	r.ticked = now
	if due {
		r.rounded = now
	}
	var again []pageWait
	for id, w := range r.pages {
		if now.Sub(w.at) >= PageWait {
			again = append(again, w)
			delete(r.pages, id) // a page that comes of it sets the wait again
		}
	}
	e.mu.Unlock()
	for _, w := range again {
		if !e.seen(w.pub, SeenFor) {
			continue
		}
		if undo, ok := e.mayAsk(w.c, w.pub); ok {
			e.askSync(context.Background(), NodeOf(w.pub), w.c, undo)
		}
	}
	if due && e.cfg.Joined != nil {
		for _, c := range e.cfg.Joined() {
			e.compareSome(c, kind)
		}
	}
	e.after(roundTick, func() { e.roundTick(run) })
}

// SyncSpace compares one space with a few of its members now, as when it is opened; at most once in
// openGap.
func (e *Engine) SyncSpace(c convlog.Conv) {
	if c.Kind != convlog.KindGroup {
		return
	}
	now := e.clock()
	e.mu.Lock()
	if at, ok := e.rounds.opened[c.ID]; ok && now.Sub(at) < openGap {
		e.mu.Unlock()
		return
	}
	e.rounds.opened[c.ID] = now
	e.mu.Unlock()
	e.compareSome(c, roundBack)
}

// roundKind says whom a round may ask.
type roundKind int

const (
	// roundBack: this node was away, or somebody opened the space: whoever a letter or a session
	// reaches, and the pauses start again.
	roundBack roundKind = iota
	// roundClock: only the members seen within SeenFor.
	roundClock
	// roundQuiet: those seen within QuietSeen.
	roundQuiet
)

// compareSome compares c with RoundPeers of the members kind allows, the ones who answered last
// first, those who stay silent after everybody else.
func (e *Engine) compareSome(c convlog.Conv, kind roundKind) {
	members := slices.Clone(e.recipients(c))
	switch kind {
	case roundClock:
		members = slices.DeleteFunc(members, func(pub [32]byte) bool { return !e.seen(pub, SeenFor) })
	case roundQuiet:
		members = slices.DeleteFunc(members, func(pub [32]byte) bool { return !e.seen(pub, QuietSeen) })
	case roundBack:
		if e.cfg.Letters == nil {
			break
		}
		book := e.addresses(c)
		var reached [][32]byte
		for _, pub := range members {
			if _, ok := book[pub]; ok || e.live(NodeOf(pub)) {
				reached = append(reached, pub)
			}
		}
		if len(reached) > 0 {
			members = reached
		}
	}
	rand.Shuffle(len(members), func(i, j int) { members[i], members[j] = members[j], members[i] })
	e.mu.Lock()
	of := func(pub [32]byte) peerRound {
		if p := e.rounds.peers[peerKey{c.ID, pub}]; p != nil {
			return *p
		}
		return peerRound{}
	}
	slices.SortStableFunc(members, func(a, b [32]byte) int {
		x, y := of(a), of(b)
		xs, ys := x.silent >= silentAfter, y.silent >= silentAfter
		switch {
		case xs && !ys:
			return 1
		case ys && !xs:
			return -1
		case xs:
			return x.asked.Compare(y.asked)
		}
		return y.answered.Compare(x.answered)
	})
	if kind == roundBack {
		for _, pub := range members {
			if p := e.rounds.peers[peerKey{c.ID, pub}]; p != nil {
				p.silent = 0
			}
		}
	}
	e.mu.Unlock()
	asked := 0
	for _, pub := range members {
		if asked == RoundPeers {
			break
		}
		undo, ok := e.mayAsk(c, pub)
		if !ok {
			continue
		}
		asked++
		ctx, cancel := context.WithTimeout(context.Background(), letterTimeout)
		e.compare(ctx, c, pub, undo)
		cancel()
	}
}

// seen says whether a member is in the network: a session is up, or a letter of it was stored in our
// queue within the last span, as far as the clock of the anchor agrees with ours.
func (e *Engine) seen(pub [32]byte, span time.Duration) bool {
	if e.live(NodeOf(pub)) {
		return true
	}
	now := e.clock()
	e.mu.Lock()
	defer e.mu.Unlock()
	at, ok := e.rounds.seen[pub]
	return ok && now.Sub(at) <= span+ClockSkew
}

// Heard notes a letter of a member that is being taken with ctx. The time it was stored is by the
// clock of the anchor, which an answer does not name: up to ClockSkew ahead of ours it counts as now,
// further ahead it says nothing.
func (e *Engine) Heard(ctx context.Context, pub [32]byte) {
	at, ok := chat.LetterStored(ctx)
	if !ok {
		return
	}
	now := e.clock()
	if at.After(now.Add(ClockSkew)) {
		return
	}
	if at.After(now) {
		at = now
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.rounds.seen) >= maxRoundPeers {
		clear(e.rounds.seen)
	}
	if at.After(e.rounds.seen[pub]) {
		e.rounds.seen[pub] = at
	}
}

// pause is how long a member that left silent requests in a row unanswered is left alone, once the
// last of them is no longer waited for.
func pause(silent int) time.Duration {
	switch {
	case silent <= 1:
		return 10 * time.Minute
	case silent == 2:
		return time.Hour
	}
	return 6 * time.Hour
}

// mayAsk says whether a request for a comparison of c may go to a member now, and notes it as waiting
// for an answer; undo takes the note back when the request did not leave. Over a session it costs
// nothing, and nothing waits.
func (e *Engine) mayAsk(c convlog.Conv, pub [32]byte) (undo func(), ok bool) {
	if e.live(NodeOf(pub)) {
		return nil, true
	}
	now := e.clock()
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.peerLocked(peerKey{c.ID, pub})
	if p.silent > 0 && now.Sub(p.asked) < AnswerWait+pause(p.silent) {
		return nil, false
	}
	asked, silent := p.asked, p.silent
	p.asked = now
	p.silent++
	return func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if p.asked.Equal(now) && p.silent == silent+1 {
			p.asked, p.silent = asked, silent
		}
	}, true
}

func (e *Engine) peerLocked(k peerKey) *peerRound {
	p := e.rounds.peers[k]
	if p == nil {
		if len(e.rounds.peers) >= maxRoundPeers {
			clear(e.rounds.peers)
		}
		p = &peerRound{}
		e.rounds.peers[k] = p
	}
	return p
}

// exchanged notes that a member of c was heard.
func (e *Engine) exchanged(c convlog.Conv, pub [32]byte) {
	now := e.clock()
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.peerLocked(peerKey{c.ID, pub})
	p.answered, p.silent = now, 0
}

// heard notes the member a message of a comparison came from.
func (e *Engine) heard(m *convlog.Sync, pub [32]byte) {
	if c, ok := e.groupOf(m); ok {
		e.exchanged(c, pub)
	}
}

// pageTaken notes that a page of a comparison brought something: the rest is looked for after a while.
func (e *Engine) pageTaken(c convlog.Conv, pub [32]byte) {
	now := e.clock()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.rounds.running {
		e.rounds.pages[c.ID] = pageWait{c, pub, now}
	}
}
