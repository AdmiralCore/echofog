package convsync

import (
	"context"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// The comparisons of the spaces by the clock: at the start, after the computer slept, when a space is
// opened and every RoundEvery, whether the window is shown or not. A round compares each space with a
// few members, those who answered last first.
const (
	// RoundEvery is the time between two rounds over the spaces.
	RoundEvery = 10 * time.Minute
	// RoundPeers is how many members of a space one round compares with.
	RoundPeers = 3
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
	// the network: only such a member, or one with a session, is asked by the clock.
	SeenFor = 10 * time.Minute
	// AnswerWait is how long a request for a comparison waits for an answer; no other one goes to the
	// member in that space meanwhile.
	AnswerWait = time.Hour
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
	silent          int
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
	peers           map[peerKey]*peerRound
	pages           map[convlog.ConvID]pageWait
	opened          map[convlog.ConvID]time.Time
}

func newRoundState() roundState {
	return roundState{peers: map[peerKey]*peerRound{}, pages: map[convlog.ConvID]pageWait{}, opened: map[convlog.ConvID]time.Time{}}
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
	due := r.rounded.IsZero() || now.Sub(r.rounded) >= RoundEvery || now.Sub(r.ticked) > sleptAfter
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
		e.askSync(context.Background(), NodeOf(w.pub), w.c)
	}
	if due && e.cfg.Joined != nil {
		for _, c := range e.cfg.Joined() {
			e.compareSome(c)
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
	e.compareSome(c)
}

// compareSome compares c with RoundPeers of its members: among those a letter or a session reaches,
// the ones who answered last first, those who stay silent after everybody else.
func (e *Engine) compareSome(c convlog.Conv) {
	members := e.recipients(c)
	if e.cfg.Letters != nil {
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
	members = slices.Clone(members)
	rand.Shuffle(len(members), func(i, j int) { members[i], members[j] = members[j], members[i] })
	now := e.clock()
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
	if len(members) > RoundPeers {
		members = members[:RoundPeers]
	}
	for _, pub := range members {
		p := e.peerLocked(peerKey{c.ID, pub})
		p.asked = now
		p.silent++
	}
	e.mu.Unlock()
	for _, pub := range members {
		ctx, cancel := context.WithTimeout(context.Background(), letterTimeout)
		_ = e.Compare(ctx, c, pub)
		cancel()
	}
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
