package convsync

import (
	"bytes"
	"context"
	"math/rand/v2"
	"time"

	"github.com/echofog/echofog-core/internal/ratelimit"
	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// Announcements of events and the check of an active group (services.md §11).
const (
	// AnnounceWait is how long a node waits after an announcement before it asks for the event: it
	// may be on its way in full.
	AnnounceWait = 300 * time.Millisecond

	maxHeads = convlog.MaxAnnouncedHeads

	// announceGap is the least time between two announcements to one member of one conversation,
	// and wantGap between two Wants that announcements of one conversation start.
	announceGap = time.Second
	wantGap     = time.Second
	// newsRate and newsBurst bound the announcements taken from one member.
	newsRate  = 1
	newsBurst = 5
	// maxAsked bounds the hashes waiting to be looked at before a Want.
	maxAsked = 64
	// maxNews bounds the members and conversations announcements are timed for.
	maxNews = 4096

	activeFor   = 10 * time.Minute
	checkEvery  = 30 * time.Second
	checkJitter = 5 * time.Second
	checkTick   = time.Second
	// checkPer is how many members one checkEvery covers: the request of a check names every author, so in a
	// larger group the checks come in proportion less often, up to checkSlowest times.
	checkPer     = 100
	checkSlowest = 10

	// firstAgain and secondAgain are when a node that holds a fresh event announces it again,
	// each up to againSpread later: what the pushes lost is asked for within ten seconds.
	firstAgain  = 3 * time.Second
	secondAgain = 8 * time.Second
	againSpread = 500 * time.Millisecond
)

type newsKey struct {
	to   [32]byte // the member's node
	conv convlog.ConvID
}

// newsOut is what goes to one member of one conversation: when the last went, and the one that
// waits for its turn.
type newsOut struct {
	last    time.Time
	waiting []byte
	armed   bool
}

// newsAsk is the Want announcements of one conversation lead to.
type newsAsk struct {
	last   time.Time
	armed  bool
	from   [32]byte // who announced last
	hashes [][]byte
}

type activeGroup struct {
	c          convlog.Conv
	seen, next time.Time
	members    int
}

// repeat is the announcements again of one conversation.
type repeat struct {
	c   convlog.Conv
	raw []byte // the newest event of the rounds under way
	// own: this node wrote one of their events, and tells every member with a session
	own bool
	// told: the first round is out. next is the newest event that came since: it gets rounds of its
	// own, and is not in the second of these.
	told    bool
	next    []byte
	nextOwn bool
}

// newsState is guarded by Engine.mu.
type newsState struct {
	out     map[newsKey]*newsOut
	ask     map[convlog.ConvID]*newsAsk
	active  map[convlog.ConvID]*activeGroup
	again   map[convlog.ConvID]*repeat
	ticking bool
	in      *ratelimit.Keyed[[32]byte]
}

func newNewsState() newsState {
	return newsState{out: map[newsKey]*newsOut{}, ask: map[convlog.ConvID]*newsAsk{}, active: map[convlog.ConvID]*activeGroup{},
		again: map[convlog.ConvID]*repeat{},
		in:    ratelimit.NewKeyed[[32]byte](newsRate, newsBurst, maxNews)}
}

func (e *Engine) after(d time.Duration, f func()) {
	if e.cfg.After != nil {
		e.cfg.After(d, f)
		return
	}
	time.AfterFunc(d, f)
}

// ---- announcing ----------------------------------------------------------------------------------------

// announce tells the online members of a group, but those in skip, that the event exists: of more than
// MeshLimit members, AnnounceFanout of those online, chosen at random — the others hear of it from those who
// took it, so what one node sends does not grow with the group. An event that is not news is not announced.
func (e *Engine) announce(c convlog.Conv, raw []byte, members [][32]byte, skip map[[32]byte]bool) {
	if e.cfg.Live == nil {
		return
	}
	ev, _, err := convlog.Decode(raw)
	if err != nil {
		return
	}
	if age := e.now().Sub(time.UnixMilli(ev.TsMs)); age > passOnNews || age < -passOnNews {
		return
	}
	var to [][32]byte
	for _, pub := range members {
		if !skip[pub] && !bytes.Equal(pub[:], ev.Author) && e.cfg.Live(NodeOf(pub)) {
			to = append(to, pub)
		}
	}
	if len(members) > MeshLimit && len(to) > AnnounceFanout {
		to = pick(to, AnnounceFanout)
	}
	if len(to) == 0 {
		return
	}
	m := e.log.News(c, raw)
	if m == nil {
		return
	}
	msg, err := convlog.EncodeSync(m)
	if err != nil {
		return
	}
	for _, pub := range to {
		e.sendNews(newsKey{NodeOf(pub), c.ID}, msg)
	}
}

// ---- announcing again ----------------------------------------------------------------------------------

// repeatNews has a fresh event of a group announced twice more: by its author to every member with
// a session, by one who took it from a push to PassOn of them. Who has it says nothing. The rounds
// are one per conversation, whatever the number of events, and announce the newest with the heads.
func (e *Engine) repeatNews(c convlog.Conv, raw []byte, own bool) {
	if c.Kind != convlog.KindGroup || e.cfg.Live == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stopped {
		return
	}
	if r := e.news.again[c.ID]; r != nil {
		if r.told {
			r.next, r.nextOwn = raw, r.nextOwn || own
		} else {
			r.raw, r.own = raw, r.own || own
		}
		return
	}
	r := &repeat{c: c, raw: raw, own: own}
	e.news.again[c.ID] = r
	e.armRepeat(r)
}

// armRepeat sets the two rounds of r. e.mu is held; After does not call back into it.
func (e *Engine) armRepeat(r *repeat) {
	first := firstAgain + time.Millisecond + rand.N(againSpread)
	second := secondAgain + rand.N(againSpread)
	e.after(first, func() {
		e.announceAgain(r, false)
		e.after(second-first, func() { e.announceAgain(r, true) })
	})
}

func (e *Engine) announceAgain(r *repeat, last bool) {
	e.mu.Lock()
	if e.stopped || e.news.again[r.c.ID] != r {
		e.mu.Unlock()
		return
	}
	raw, own := r.raw, r.own
	r.told = true
	e.mu.Unlock()
	members := e.recipients(r.c)
	if !own {
		var here [][32]byte
		for _, pub := range members {
			if e.live(NodeOf(pub)) {
				here = append(here, pub)
			}
		}
		members = pick(here, PassOn)
	}
	e.announce(r.c, raw, members, nil)
	if !last {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if r.next == nil {
		delete(e.news.again, r.c.ID)
		return
	}
	r.raw, r.own, r.told, r.next, r.nextOwn = r.next, r.nextOwn, false, nil, false
	e.armRepeat(r)
}

// sendNews sends an announcement now, or when the member's turn comes; the newest takes the place
// of one that still waits.
func (e *Engine) sendNews(k newsKey, msg []byte) {
	now := e.now()
	e.mu.Lock()
	o := e.news.out[k]
	if o == nil {
		if len(e.news.out) >= maxNews {
			for key, x := range e.news.out {
				if !x.armed && now.Sub(x.last) >= announceGap {
					delete(e.news.out, key)
				}
			}
			if len(e.news.out) >= maxNews {
				e.mu.Unlock()
				return // the sync brings the event
			}
		}
		o = &newsOut{}
		e.news.out[k] = o
	}
	if !o.armed && now.Sub(o.last) >= announceGap {
		o.last = now
		e.mu.Unlock()
		e.sendSyncBytes(k.to, msg)
		return
	}
	o.waiting = msg
	if o.armed {
		e.mu.Unlock()
		return
	}
	o.armed = true
	d := o.last.Add(announceGap).Sub(now)
	e.mu.Unlock()
	e.after(d, func() {
		e.mu.Lock()
		msg := o.waiting
		o.waiting, o.armed, o.last = nil, false, e.now()
		e.mu.Unlock()
		e.sendSyncBytes(k.to, msg)
	})
}

func (e *Engine) sendSyncBytes(node [32]byte, b []byte) {
	_ = e.send(context.Background(), node, &chatpb.PersonalMessageProto{ConvSync: b}) // in the journal
}

// ---- hearing -------------------------------------------------------------------------------------------

// onNews takes an announcement from a participant: what this node lacks of it is asked for after
// AnnounceWait. An announcement is never passed on.
func (e *Engine) onNews(from [32]byte, pub [32]byte, ih *convlog.IHave) {
	if !e.news.in.AllowAt(from, 1, e.now()) {
		return
	}
	var cid convlog.ConvID
	if len(ih.GetConv()) != len(cid) || len(ih.GetEvent()) != 32 || len(ih.GetHeads()) > maxHeads || e.cfg.Groups == nil {
		return
	}
	hashes := [][]byte{ih.GetEvent()}
	for _, h := range ih.GetHeads() {
		if len(h) != 32 {
			return
		}
		hashes = append(hashes, h)
	}
	copy(cid[:], ih.GetConv())
	c, ok := e.cfg.Groups(cid)
	if !ok || c.Kind != convlog.KindGroup || !e.log.Participant(c, peerIDOf(pub)) || !e.log.Lacks(c, hashes) {
		return
	}
	now := e.now()
	e.mu.Lock()
	a := e.news.ask[cid]
	if a == nil {
		a = &newsAsk{}
		e.news.ask[cid] = a // one per group this node is in
	}
	a.from = from
	a.hashes = append(a.hashes, hashes...)
	if n := len(a.hashes) - maxAsked; n > 0 {
		a.hashes = a.hashes[n:]
	}
	if a.armed {
		e.mu.Unlock()
		return
	}
	a.armed = true
	d := max(AnnounceWait, a.last.Add(wantGap).Sub(now))
	e.mu.Unlock()
	e.after(d, func() {
		e.mu.Lock()
		from, hashes := a.from, a.hashes
		a.armed, a.hashes = false, nil
		e.mu.Unlock()
		if !e.log.Lacks(c, hashes) {
			return // it came meanwhile
		}
		e.mu.Lock()
		a.last = e.now()
		e.mu.Unlock()
		e.askSync(context.Background(), from, c, nil)
	})
}

// ---- the check of an active group ----------------------------------------------------------------------

// interval is the time to the next check of a group of so many members: checkEvery, plus or minus checkJitter,
// times the hundreds of members, at most checkSlowest.
func interval(members int) time.Duration {
	n := min(max((members+checkPer-1)/checkPer, 1), checkSlowest)
	return time.Duration(n) * (checkEvery - checkJitter + rand.N(2*checkJitter))
}

// markActive notes that an event of a group was just written or taken.
func (e *Engine) markActive(c convlog.Conv) {
	if c.Kind != convlog.KindGroup {
		return
	}
	now := e.now()
	e.mu.Lock()
	g := e.news.active[c.ID]
	fresh := g == nil || now.Sub(g.seen) > activeFor
	e.mu.Unlock()
	members := 0
	if fresh {
		members = len(e.recipients(c)) // once for a spell of activity, not for every event
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if g = e.news.active[c.ID]; g == nil || now.Sub(g.seen) > activeFor {
		g = &activeGroup{c: c, members: members, next: now.Add(interval(members))}
		e.news.active[c.ID] = g
	}
	g.seen = now
	if !e.news.ticking && !e.stopped {
		e.news.ticking = true
		e.after(checkTick, e.tick)
	}
}

// SetWindowOpen says whether the application's window is shown. Active groups are checked either
// way: a node with no window, a bot or a phone in a pocket, misses pushes too.
func (e *Engine) SetWindowOpen(bool) {}

// tick compares every active group that is due with one of its online members, as long as there is
// an active one.
func (e *Engine) tick() {
	now := e.now()
	e.mu.Lock()
	if e.stopped || len(e.news.active) == 0 {
		e.news.ticking = false
		e.mu.Unlock()
		return
	}
	var due []convlog.Conv
	for id, g := range e.news.active {
		switch {
		case now.Sub(g.seen) > activeFor:
			delete(e.news.active, id)
		case !now.Before(g.next):
			g.next = now.Add(interval(g.members))
			due = append(due, g.c)
		}
	}
	e.mu.Unlock()
	for _, c := range due {
		e.check(c)
	}
	e.after(checkTick, e.tick)
}

func (e *Engine) check(c convlog.Conv) {
	if e.cfg.Live == nil {
		return
	}
	var online [][32]byte
	for _, pub := range e.recipients(c) {
		if e.cfg.Live(NodeOf(pub)) {
			online = append(online, pub)
		}
	}
	if len(online) > 0 {
		_ = e.Compare(context.Background(), c, pick(online, 1)[0])
	}
}
