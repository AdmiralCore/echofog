package dice

import (
	"io"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

// ---- a small network of engines ---------------------------------------------------------------------------

type delivery struct {
	from, to int
	ev       Event
}

type tnode struct {
	idx      int
	id       ID
	eng      *Engine
	outs     []Output
	absent   map[ID]bool // accounts this node sees as not in the call
	fresh    map[ID]bool
	impaired bool
	size     int
	net      *tnet
}

type tnet struct {
	t     *testing.T
	now   time.Time
	nodes []*tnode
	queue []delivery
	log   []sent
	drop  func(from, to int, ev Event) bool // true: the message is lost
}

type sent struct {
	from int
	ev   Event
}

func (n *tnode) InCall(id ID) bool              { return !n.absent[id] }
func (n *tnode) Fresh(id ID) bool               { return n.fresh[id] }
func (n *tnode) CallSize() int                  { return n.size }
func (n *tnode) ImpairedSince(t time.Time) bool { return n.impaired }
func (n *tnode) Send(ev Event) {
	n.net.log = append(n.net.log, sent{n.idx, ev})
	for j := range n.net.nodes {
		if j != n.idx {
			n.net.queue = append(n.net.queue, delivery{n.idx, j, ev})
		}
	}
}

func newNet(t *testing.T, count int) *tnet {
	n := &tnet{t: t, now: time.Unix(1_800_000_000, 0)}
	for i := 0; i < count; i++ {
		tn := &tnode{idx: i, id: id(byte(i + 1)), net: n, absent: map[ID]bool{}, fresh: map[ID]bool{}, size: count}
		r := rand.New(rand.NewPCG(uint64(i+1), 99))
		tn.eng = New(Config{Self: tn.id, Ctx: testCtx, Host: tn, Rand: readerOf(r), Out: func(o Output) { tn.outs = append(tn.outs, o) }})
		n.nodes = append(n.nodes, tn)
	}
	return n
}

type prng struct{ r *rand.Rand }

func (p prng) Read(b []byte) (int, error) {
	for i := range b {
		b[i] = byte(p.r.Uint32())
	}
	return len(b), nil
}

func readerOf(r *rand.Rand) io.Reader { return prng{r} }

func (n *tnet) flush() {
	for len(n.queue) > 0 {
		d := n.queue[0]
		n.queue = n.queue[1:]
		if n.drop != nil && n.drop(d.from, d.to, d.ev) {
			continue
		}
		n.nodes[d.to].eng.Handle(n.nodes[d.from].id, d.ev, n.now)
	}
}

func (n *tnet) advance(d time.Duration) {
	n.now = n.now.Add(d)
	for _, nd := range n.nodes {
		nd.eng.Tick(n.now)
	}
	n.flush()
}

func (n *tnet) open(from, sides int) {
	if err := n.nodes[from].eng.Open(sides, n.now); err != nil {
		n.t.Fatalf("Open: %v", err)
	}
	n.flush()
}

// run goes through a whole honest roll: commits, close, reveals, settle.
func (n *tnet) run(opener, sides int) {
	n.open(opener, sides)
	n.advance(CommitWindow)
	n.advance(time.Second)
	n.advance(SettleTime)
}

func last(outs []Output, phase string) (Output, bool) {
	for i := len(outs) - 1; i >= 0; i-- {
		if outs[i].Phase == phase {
			return outs[i], true
		}
	}
	return Output{}, false
}

func count(outs []Output, phase string) int {
	c := 0
	for _, o := range outs {
		if o.Phase == phase {
			c++
		}
	}
	return c
}

// ---- an honest roll -----------------------------------------------------------------------------------------

func TestEveryNodeShowsTheSameVerifiedValue(t *testing.T) {
	for _, sides := range Sides {
		n := newNet(t, 4)
		n.run(0, sides)
		var want int
		for i, nd := range n.nodes {
			r, ok := last(nd.outs, "result")
			if !ok {
				t.Fatalf("d%d: node %d shows no result: %+v", sides, i, nd.outs)
			}
			if !r.Verified || len(r.Parts) != 4 || r.Value < 1 || r.Value > sides {
				t.Fatalf("d%d: node %d: %+v", sides, i, r)
			}
			if i == 0 {
				want = r.Value
			} else if r.Value != want {
				t.Fatalf("d%d: node %d shows %d, node 0 shows %d", sides, i, r.Value, want)
			}
			if count(nd.outs, "void") != 0 {
				t.Fatalf("d%d: node %d voided an honest roll: %+v", sides, i, nd.outs)
			}
		}
	}
}

// The value is a function of the secrets that were committed: computed here from the secrets alone, it is what every
// node shows, so nothing that happens after the commitments can change it (dice.md D2).
func TestTheValueIsTheFunctionOfTheCommittedSecrets(t *testing.T) {
	n := newNet(t, 3)
	n.run(1, 20)
	var rk rollKey
	for k := range n.nodes[0].eng.rolls {
		rk = k
	}
	var ms []Member
	var secrets [][32]byte
	for _, nd := range n.nodes {
		r := nd.eng.rolls[rk]
		ms = append(ms, Member{ID: nd.id, H: Commit(testCtx, rk.O, rk.I, 20, nd.id, r.secret)})
	}
	SortMembers(ms)
	for _, m := range ms {
		for _, nd := range n.nodes {
			if nd.id == m.ID {
				secrets = append(secrets, nd.eng.rolls[rk].secret)
			}
		}
	}
	want := Value(Seed(Manifest(testCtx, rk.O, rk.I, 20, ms), secrets), 20)
	for i, nd := range n.nodes {
		r, _ := last(nd.outs, "result")
		if r.Value != want {
			t.Errorf("node %d shows %d, the secrets give %d", i, r.Value, want)
		}
	}
}

func TestABystanderVerifiesTheSameValue(t *testing.T) {
	n := newNet(t, 4)
	n.nodes[3].eng.SetParticipating(false)
	n.run(0, 12)
	by, ok := last(n.nodes[3].outs, "result")
	if !ok || !by.Verified {
		t.Fatalf("the bystander shows %+v", n.nodes[3].outs)
	}
	r0, _ := last(n.nodes[0].outs, "result")
	if by.Value != r0.Value || len(by.Parts) != 3 {
		t.Fatalf("bystander %+v, participant %+v", by, r0)
	}
}

func TestARollOfOneIsNeverAResult(t *testing.T) {
	n := newNet(t, 3)
	n.nodes[1].eng.SetParticipating(false)
	n.nodes[2].eng.SetParticipating(false)
	n.open(0, 6)
	n.advance(CommitWindow)
	n.advance(ExpireAfter)
	for i, nd := range n.nodes {
		if _, ok := last(nd.outs, "result"); ok {
			t.Errorf("node %d shows a result of one participant", i)
		}
	}
	if n.nodes[0].eng.LeftOut(n.nodes[1].id, n.now) {
		t.Error("a node that did not take part was left out")
	}
}

// ---- who steers: nobody ---------------------------------------------------------------------------------------

// attacker is an account the test drives by hand: it sends what it likes.
type attacker struct {
	id     ID
	secret [32]byte
}

func (a attacker) commit(ctx Ctx, o ID, i RollID, n int) Event {
	return Event{Ph: PhaseCommit, O: o, I: i, H: Commit(ctx, o, i, n, a.id, a.secret)}
}

func (n *tnet) inject(to int, from ID, ev Event) { n.nodes[to].eng.Handle(from, ev, n.now) }

// opened returns the roll key the opener (node idx) opened, from the log.
func (n *tnet) opened(idx int) (rollKey, int) {
	for _, s := range n.log {
		if s.from == idx && s.ev.Ph == PhaseOpen {
			return rollKey{n.nodes[idx].id, s.ev.I}, s.ev.N
		}
	}
	n.t.Fatal("no open was sent")
	return rollKey{}, 0
}

func TestAParticipantThatRevealsOtherThanPromisedVoidsTheRollAndIsLeftOutForTheCall(t *testing.T) {
	n := newNet(t, 3) // nodes 0, 1, 2; the attacker is a fourth account
	atk := attacker{id: id(50), secret: secret(4, 4)}
	n.open(0, 6)
	rk, sides := n.opened(0)
	for i := range n.nodes {
		n.inject(i, atk.id, atk.commit(testCtx, rk.O, rk.I, sides))
	}
	n.advance(CommitWindow) // the opener closes with the four
	liar := Event{Ph: PhaseReveal, O: rk.O, I: rk.I, S: secret(5, 5), NM: true}
	for i := range n.nodes {
		n.inject(i, atk.id, liar)
	}
	n.flush()
	n.advance(time.Second)
	for i, nd := range n.nodes {
		v, ok := last(nd.outs, "void")
		if !ok || v.Reason != "mismatch" || !slices.Contains(v.AtFault, atk.id) {
			t.Fatalf("node %d: %+v", i, nd.outs)
		}
		if _, ok := last(nd.outs, "result"); ok {
			t.Fatalf("node %d shows a result of a roll with a lie in it", i)
		}
		if !nd.eng.LeftOut(atk.id, n.now.Add(24*time.Hour)) {
			t.Errorf("node %d: a provable failure must last for the call", i)
		}
	}
}

// the last to reveal cannot choose: its secret is fixed. Whatever it reveals later is the secret it committed, or it is a
// lie, and a lie is a mismatch. With the same other secrets, the committed secret always gives the same value.
func TestTheLastRevealerCanOnlyWithholdAndWithholdingVoidsAndFlags(t *testing.T) {
	n := newNet(t, 4)
	withheld := 3
	n.drop = func(from, to int, ev Event) bool { return from == withheld && ev.Ph == PhaseReveal }
	n.open(0, 6)
	n.advance(CommitWindow)
	n.advance(RevealWindow)
	for i := 0; i < 3; i++ {
		nd := n.nodes[i]
		v, ok := last(nd.outs, "void")
		if !ok || v.Reason != "noreveal" || !slices.Equal(v.AtFault, []ID{n.nodes[withheld].id}) {
			t.Fatalf("node %d: %+v", i, nd.outs)
		}
		if _, ok := last(nd.outs, "result"); ok {
			t.Fatalf("node %d shows a result of a roll that was cancelled", i)
		}
	}
	// the flag comes after the grace, when the reveal still has not come
	n.advance(RevealGrace)
	for i := 0; i < 3; i++ {
		if !n.nodes[i].eng.LeftOut(n.nodes[withheld].id, n.now) {
			t.Errorf("node %d did not leave out who withheld", i)
		}
		if n.nodes[i].eng.LeftOut(n.nodes[withheld].id, n.now.Add(LeftOutShort+time.Second)) {
			t.Errorf("node %d: the first unprovable flag must end after 10 minutes", i)
		}
	}
}

func TestTheSecondUnprovableFlagLastsForTheCall(t *testing.T) {
	n := newNet(t, 4)
	n.drop = func(from, to int, ev Event) bool { return from == 3 && ev.Ph == PhaseReveal }
	for round := 0; round < 2; round++ {
		n.nodes[0].eng.Clear()
		n.open(0, 6)
		n.advance(CommitWindow)
		n.advance(RevealWindow + RevealGrace)
		n.advance(LeftOutShort + time.Second) // the first flag has ended before the second roll
	}
	if !n.nodes[0].eng.LeftOut(n.nodes[3].id, n.now.Add(48*time.Hour)) {
		t.Fatal("the second unprovable flag of a call must last until the call ends")
	}
}

func TestAReveallateByLessThanTheGraceIsNotAFlag(t *testing.T) {
	n := newNet(t, 3)
	hold := []delivery{}
	n.drop = func(from, to int, ev Event) bool {
		if from == 2 && ev.Ph == PhaseReveal {
			hold = append(hold, delivery{from, to, ev})
			return true
		}
		return false
	}
	n.open(0, 6)
	n.advance(CommitWindow)
	n.advance(RevealWindow) // void at the end of the window
	n.drop = nil
	n.advance(2 * time.Second) // the reveal comes 2 s late
	for _, d := range hold {
		n.nodes[d.to].eng.Handle(n.nodes[d.from].id, d.ev, n.now)
	}
	n.advance(RevealGrace)
	for i := 0; i < 2; i++ {
		if _, ok := last(n.nodes[i].outs, "result"); ok {
			t.Errorf("node %d: a late reveal must not bring the result back", i)
		}
		if n.nodes[i].eng.LeftOut(n.nodes[2].id, n.now) {
			t.Errorf("node %d flagged a reveal that was only late", i)
		}
	}
}

func TestADropAfterCloseBeforeTheRevealIsAFlag(t *testing.T) {
	n := newNet(t, 4)
	hold := func(from, to int, ev Event) bool { return from == 2 && ev.Ph == PhaseReveal }
	n.drop = hold
	n.open(0, 6)
	n.advance(CommitWindow)
	for _, nd := range n.nodes {
		nd.eng.Gone(n.nodes[2].id, n.now) // the session of node 2 ended after the close
	}
	for i := range n.nodes {
		if i == 2 {
			continue
		}
		v, ok := last(n.nodes[i].outs, "void")
		if !ok || v.Reason != "left" {
			t.Fatalf("node %d: %+v", i, n.nodes[i].outs)
		}
		if !n.nodes[i].eng.LeftOut(n.nodes[2].id, n.now) {
			t.Errorf("node %d did not leave out who dropped in the roll", i)
		}
	}
}

func TestACommitAndLeaveBeforeCloseCannotVoidForFree(t *testing.T) {
	n := newNet(t, 4)
	n.open(0, 6)
	// node 3 has committed and left the call before close: the opener does not list it
	for _, nd := range n.nodes {
		nd.absent = map[ID]bool{n.nodes[3].id: true}
	}
	n.nodes[3].absent = map[ID]bool{}
	n.advance(CommitWindow)
	n.advance(time.Second)
	n.advance(SettleTime)
	for i := 0; i < 3; i++ {
		r, ok := last(n.nodes[i].outs, "result")
		if !ok || len(r.Parts) != 3 {
			t.Fatalf("node %d: an account that left was listed or the roll was voided: %+v", i, n.nodes[i].outs)
		}
	}
}

func TestAListedParticipantThatIsNotInTheCallVoidsAndIsFlagged(t *testing.T) {
	n := newNet(t, 3)
	n.open(0, 6)
	// a modified opener lists node 2, which node 1 sees gone
	n.nodes[1].absent[n.nodes[2].id] = true
	n.advance(CommitWindow)
	v, ok := last(n.nodes[1].outs, "void")
	if !ok || v.Reason != "left" || !slices.Contains(v.AtFault, n.nodes[2].id) {
		t.Fatalf("%+v", n.nodes[1].outs)
	}
}

// ---- two views of one roll -------------------------------------------------------------------------------------

// A malicious opener (driven by hand) shows two honest members two different closes, with different timing. No two
// numbers are shown; the node that finishes later sees a stray, voids, and flags the opener and the sender.
func TestASplitCloseNeverShowsTwoNumbers(t *testing.T) {
	for _, lateOpen := range []time.Duration{0, 4 * time.Second, 12 * time.Second, 25 * time.Second} {
		n := newNet(t, 2) // H1 = node 0, H2 = node 1
		o := attacker{id: id(60), secret: secret(6, 6)}
		i := RollID{7}
		n.nodes[0].size, n.nodes[1].size = 3, 3
		open := Event{Ph: PhaseOpen, I: i, N: 6}
		h1, h2 := n.nodes[0], n.nodes[1]
		start := n.now
		type step struct {
			at time.Duration
			do func()
		}
		steps := []step{
			{0, func() { n.inject(0, o.id, open); n.inject(0, o.id, o.commit(testCtx, o.id, i, 6)); n.flush() }},
			{lateOpen, func() { n.inject(1, o.id, open); n.inject(1, o.id, o.commit(testCtx, o.id, i, 6)); n.flush() }},
			// the opener closes each view as soon as its window ends, with its own composition
			{CommitWindow, func() {
				n.inject(0, o.id, Event{Ph: PhaseClose, I: i, P: sortedPrefixes(o.id, h1.id)})
				n.inject(0, o.id, Event{Ph: PhaseReveal, O: o.id, I: i, S: o.secret, M: manifestOf(o, h1, i, 6, n)})
				n.flush()
			}},
			{lateOpen + CommitWindow, func() {
				n.inject(1, o.id, Event{Ph: PhaseClose, I: i, P: sortedPrefixes(o.id, h2.id)})
				n.inject(1, o.id, Event{Ph: PhaseReveal, O: o.id, I: i, S: o.secret, M: manifestOf(o, h2, i, 6, n)})
				n.flush()
			}},
		}
		slices.SortStableFunc(steps, func(a, b step) int { return int(a.at - b.at) })
		for _, st := range steps {
			if d := start.Add(st.at).Sub(n.now); d > 0 {
				n.advance(d)
			}
			st.do()
		}
		n.advance(2 * (SettleTime + CommitWindow))
		r1, ok1 := last(h1.outs, "result")
		r2, ok2 := last(h2.outs, "result")
		if ok1 && ok2 {
			t.Fatalf("late open %v: both views showed a result of a split roll (%d and %d)", lateOpen, r1.Value, r2.Value)
		}
		if lateOpen >= 12*time.Second && !ok1 {
			t.Fatalf("late open %v: the view that finished long before the other one saw anything lost its final result: %+v", lateOpen, h1.outs)
		}
		if lateOpen >= 12*time.Second && ok2 {
			t.Fatalf("late open %v: the late view showed a result", lateOpen)
		}
	}
}

func sortedPrefixes(a, b ID) []Prefix {
	ps := []Prefix{a.Prefix(), b.Prefix()}
	slices.SortFunc(ps, func(x, y Prefix) int { return slices.Compare(x[:], y[:]) })
	return ps
}

func manifestOf(o attacker, h *tnode, i RollID, sides int, n *tnet) [32]byte {
	hc := h.eng.rolls[rollKey{o.id, i}]
	ms := []Member{{ID: o.id, H: Commit(testCtx, o.id, i, sides, o.id, o.secret)}, {ID: h.id, H: hc.myH}}
	SortMembers(ms)
	return Manifest(testCtx, o.id, i, sides, ms)
}

func TestAStrayBeforeTheResultVoidsAndFlagsTheOpenerAndTheSender(t *testing.T) {
	n := newNet(t, 3)
	x := attacker{id: id(70), secret: secret(7, 7)}
	n.open(0, 6)
	rk, sides := n.opened(0)
	// x hides its commit from the opener (node 0) and shows it to the others
	n.inject(1, x.id, x.commit(testCtx, rk.O, rk.I, sides))
	n.inject(2, x.id, x.commit(testCtx, rk.O, rk.I, sides))
	n.advance(CommitWindow)
	// the opener's close lists 0, 1, 2; x reveals what it committed
	rv := Event{Ph: PhaseReveal, O: rk.O, I: rk.I, S: x.secret, NM: true}
	n.inject(1, x.id, rv)
	n.inject(2, x.id, rv)
	n.flush()
	for _, i := range []int{1, 2} {
		v, ok := last(n.nodes[i].outs, "void")
		if !ok || v.Reason != "twoviews" || !slices.Contains(v.AtFault, x.id) || !slices.Contains(v.AtFault, rk.O) {
			t.Fatalf("node %d: %+v", i, n.nodes[i].outs)
		}
		if !n.nodes[i].eng.LeftOut(x.id, n.now) || !n.nodes[i].eng.LeftOut(rk.O, n.now) {
			t.Errorf("node %d: both must be left out for 10 minutes", i)
		}
	}
}

func TestAStrayAfterTheShownResultCancelsNothingAndFlagsNobody(t *testing.T) {
	n := newNet(t, 3)
	x := attacker{id: id(70), secret: secret(7, 7)}
	n.open(0, 6)
	rk, sides := n.opened(0)
	n.inject(1, x.id, x.commit(testCtx, rk.O, rk.I, sides))
	n.advance(CommitWindow)
	n.advance(time.Second)
	n.advance(SettleTime) // node 1 shows its result: final
	before, ok := last(n.nodes[1].outs, "result")
	if !ok {
		t.Fatalf("%+v", n.nodes[1].outs)
	}
	n.inject(1, x.id, Event{Ph: PhaseReveal, O: rk.O, I: rk.I, S: x.secret, NM: true})
	n.advance(time.Second)
	after, _ := last(n.nodes[1].outs, "result")
	if after.Value != before.Value || count(n.nodes[1].outs, "void") != 0 {
		t.Fatalf("a shown result was cancelled: %+v", n.nodes[1].outs)
	}
	if n.nodes[1].eng.LeftOut(x.id, n.now) || n.nodes[1].eng.LeftOut(rk.O, n.now) {
		t.Error("a stray after the result flagged somebody")
	}
	if _, ok := last(n.nodes[1].outs, "info"); !ok {
		t.Error("the node did not tell the screen that another view existed")
	}
}

// a fresh member's commit is not stored and its reveal is ignored: a throw-away account cannot cancel or frame
func TestAStrayFromAFreshMemberIsIgnored(t *testing.T) {
	n := newNet(t, 3)
	x := attacker{id: id(70), secret: secret(7, 7)}
	for _, nd := range n.nodes {
		nd.fresh[x.id] = true
	}
	n.open(0, 6)
	rk, sides := n.opened(0)
	n.inject(1, x.id, x.commit(testCtx, rk.O, rk.I, sides))
	n.inject(2, x.id, x.commit(testCtx, rk.O, rk.I, sides))
	n.advance(CommitWindow)
	n.inject(1, x.id, Event{Ph: PhaseReveal, O: rk.O, I: rk.I, S: x.secret, NM: true})
	n.inject(2, x.id, Event{Ph: PhaseReveal, O: rk.O, I: rk.I, S: x.secret, NM: true})
	n.advance(time.Second)
	n.advance(SettleTime)
	for i, nd := range n.nodes {
		if _, ok := last(nd.outs, "result"); !ok || count(nd.outs, "void") != 0 {
			t.Fatalf("node %d: a fresh member's stray cancelled the roll: %+v", i, nd.outs)
		}
		if nd.eng.LeftOut(x.id, n.now) || nd.eng.LeftOut(rk.O, n.now) {
			t.Errorf("node %d flagged somebody for a fresh member's stray", i)
		}
	}
}

func TestAnOpenThatNeverClosesExpiresAndFlagsTheOpener(t *testing.T) {
	n := newNet(t, 3)
	o := attacker{id: id(80), secret: secret(8, 8)}
	i := RollID{3}
	n.inject(0, o.id, Event{Ph: PhaseOpen, I: i, N: 6})
	n.flush()
	n.advance(ExpireAfter)
	v, ok := last(n.nodes[0].outs, "void")
	if !ok || v.Reason != "expired" || !slices.Contains(v.AtFault, o.id) {
		t.Fatalf("%+v", n.nodes[0].outs)
	}
	if !n.nodes[0].eng.LeftOut(o.id, n.now) {
		t.Error("the opener of a roll nobody got the close of must be left out")
	}
	// the slot is free at once
	if err := n.nodes[0].eng.Open(6, n.now); err != nil {
		t.Errorf("the slot of an expired roll was not freed: %v", err)
	}
}

func TestACloseWithoutTheOpenerIsDropped(t *testing.T) {
	n := newNet(t, 2)
	o := attacker{id: id(80), secret: secret(8, 8)}
	i := RollID{4}
	n.inject(0, o.id, Event{Ph: PhaseOpen, I: i, N: 6})
	n.flush()
	n.advance(CommitWindow)
	n.inject(0, o.id, Event{Ph: PhaseClose, I: i, P: sortedPrefixes(n.nodes[0].id, n.nodes[1].id)})
	n.advance(time.Second)
	if _, ok := last(n.nodes[0].outs, "close"); ok {
		t.Fatalf("a close that does not name its opener was accepted: %+v", n.nodes[0].outs)
	}
}

func TestEquivocationIsProvable(t *testing.T) {
	n := newNet(t, 2)
	o := attacker{id: id(80), secret: secret(8, 8)}
	i := RollID{5}
	n.inject(0, o.id, Event{Ph: PhaseOpen, I: i, N: 6})
	n.flush()
	// two different commits of one account
	a := attacker{id: id(81), secret: secret(9, 1)}
	b := attacker{id: id(81), secret: secret(9, 2)}
	n.inject(0, a.id, a.commit(testCtx, o.id, i, 6))
	n.inject(0, b.id, b.commit(testCtx, o.id, i, 6))
	v, ok := last(n.nodes[0].outs, "void")
	if !ok || v.Reason != "equivocation" || !n.nodes[0].eng.LeftOut(a.id, n.now.Add(24*time.Hour)) {
		t.Fatalf("two commits: %+v", n.nodes[0].outs)
	}
	// two different closes of one opener
	n2 := newNet(t, 2)
	n2.inject(0, o.id, Event{Ph: PhaseOpen, I: i, N: 6})
	n2.inject(0, a.id, a.commit(testCtx, o.id, i, 6))
	n2.inject(0, o.id, o.commit(testCtx, o.id, i, 6))
	n2.advance(CommitWindow)
	n2.inject(0, o.id, Event{Ph: PhaseClose, I: i, P: sortedPrefixes(o.id, a.id)})
	n2.inject(0, o.id, Event{Ph: PhaseClose, I: i, P: sortedPrefixes(o.id, n2.nodes[0].id)})
	v, ok = last(n2.nodes[0].outs, "void")
	if !ok || v.Reason != "equivocation" || !n2.nodes[0].eng.LeftOut(o.id, n2.now.Add(24*time.Hour)) {
		t.Fatalf("two closes: %+v", n2.nodes[0].outs)
	}
}

// a commit hidden from one node: that node reveals with an empty m, nobody is flagged, the others verify
func TestAHiddenCommitMakesTheNodeRevealWithAnEmptyManifest(t *testing.T) {
	n := newNet(t, 4)
	n.drop = func(from, to int, ev Event) bool { return ev.Ph == PhaseCommit && from == 1 && to == 2 }
	n.run(0, 6)
	for _, i := range []int{0, 1, 3} {
		r, ok := last(n.nodes[i].outs, "result")
		if !ok || !r.Verified {
			t.Fatalf("node %d: %+v", i, n.nodes[i].outs)
		}
	}
	if _, ok := last(n.nodes[2].outs, "uncheckable"); !ok {
		t.Fatalf("the node that lacked a commit must say it could not check: %+v", n.nodes[2].outs)
	}
	if _, ok := last(n.nodes[2].outs, "result"); ok {
		t.Fatal("the node that lacked a commit showed a result")
	}
	for i, nd := range n.nodes {
		for j := range n.nodes {
			if nd.eng.LeftOut(n.nodes[j].id, n.now) {
				t.Errorf("node %d flagged node %d for a hidden commit", i, j)
			}
		}
	}
}

func TestANodeInTroubleFlagsNobodyForWhatItCannotProve(t *testing.T) {
	n := newNet(t, 3)
	n.drop = func(from, to int, ev Event) bool { return from == 2 && ev.Ph == PhaseReveal }
	n.nodes[0].impaired = true
	n.open(0, 6)
	n.advance(CommitWindow)
	n.advance(RevealWindow + RevealGrace)
	if n.nodes[0].eng.LeftOut(n.nodes[2].id, n.now) {
		t.Error("an impaired node flagged for a failure it could not prove")
	}
	if !n.nodes[1].eng.LeftOut(n.nodes[2].id, n.now) {
		t.Error("a node that was not impaired must flag")
	}
	// a provable failure still counts
	m := newNet(t, 3)
	atk := attacker{id: id(50), secret: secret(4, 4)}
	m.nodes[0].impaired = true
	m.open(0, 6)
	rk, sides := m.opened(0)
	for i := range m.nodes {
		m.inject(i, atk.id, atk.commit(testCtx, rk.O, rk.I, sides))
	}
	m.advance(CommitWindow)
	m.inject(0, atk.id, Event{Ph: PhaseReveal, O: rk.O, I: rk.I, S: secret(5, 5), NM: true})
	if !m.nodes[0].eng.LeftOut(atk.id, m.now.Add(time.Hour)) {
		t.Error("an impaired node must still flag what it has proof of")
	}
}

func TestFreshMembersAreNeitherListedNorCommitted(t *testing.T) {
	n := newNet(t, 4)
	for _, nd := range n.nodes {
		nd.fresh[n.nodes[3].id] = true
	}
	n.nodes[3].fresh[n.nodes[3].id] = true
	n.run(0, 6)
	r, ok := last(n.nodes[0].outs, "result")
	if !ok || len(r.Parts) != 3 {
		t.Fatalf("a fresh member took part: %+v", n.nodes[0].outs)
	}
	if err := n.nodes[3].eng.Open(6, n.now); err != ErrNotAllowed {
		t.Errorf("a fresh member opened a roll: %v", err)
	}
	for i := 0; i < 3; i++ {
		if n.nodes[i].eng.LeftOut(n.nodes[3].id, n.now) {
			t.Errorf("node %d flagged a fresh member that only stayed out", i)
		}
	}
}

// ---- the receiver's limits -------------------------------------------------------------------------------------

func TestOpenRefusesWhatSection63Refuses(t *testing.T) {
	n := newNet(t, 3)
	e := n.nodes[0].eng
	if err := e.Open(7, n.now); err != ErrSides {
		t.Errorf("7 sides: %v", err)
	}
	n.nodes[0].size = MaxCallMembers + 1
	if err := e.Open(6, n.now); err != ErrTooMany {
		t.Errorf("33 members: %v", err)
	}
	n.nodes[0].size = 3
	if err := e.Open(6, n.now); err != nil {
		t.Fatal(err)
	}
	if err := e.Open(6, n.now); err != ErrUnderWay {
		t.Errorf("a second roll of the same opener: %v", err)
	}
	e.SetParticipating(false)
	e2 := newNet(t, 2).nodes[0].eng
	e2.SetParticipating(false)
	if err := e2.Open(6, time.Now()); err != ErrNotAllowed {
		t.Errorf("a node that does not take part opened: %v", err)
	}
}

func TestTheReceiverKeepsTwoRollsOneOpenerOne(t *testing.T) {
	n := newNet(t, 1)
	e := n.nodes[0].eng
	for k := byte(0); k < 10; k++ {
		e.Handle(id(100+k), Event{Ph: PhaseOpen, I: RollID{k + 1}, N: 6}, n.now)
	}
	if got := len(e.rolls); got != maxRolls {
		t.Fatalf("%d rolls under way, the limit is %d", got, maxRolls)
	}
	// one opener, two opens: the second is ignored
	e2 := newNet(t, 1).nodes[0].eng
	e2.Handle(id(100), Event{Ph: PhaseOpen, I: RollID{1}, N: 6}, n.now)
	e2.Handle(id(100), Event{Ph: PhaseOpen, I: RollID{2}, N: 6}, n.now)
	if len(e2.rolls) != 1 {
		t.Fatalf("an opener held %d rolls", len(e2.rolls))
	}
	// an open of a pair seen already is ignored, also after the roll was forgotten
	e2.Handle(id(100), Event{Ph: PhaseOpen, I: RollID{1}, N: 6}, n.now)
	if len(e2.rolls) != 1 {
		t.Fatal("a repeated open made a second roll")
	}
}

func TestTheReceiversMemoryIsBounded(t *testing.T) {
	n := newNet(t, 1)
	e := n.nodes[0].eng
	// early commits and reveals of rolls nobody opened: at most 16 + 16, and 4 per sender
	for k := 0; k < 500; k++ {
		from := id(byte(1 + k%200))
		key := RollID{byte(k), byte(k >> 8)}
		e.Handle(from, Event{Ph: PhaseCommit, O: id(9), I: key, H: [32]byte{byte(k)}}, n.now)
		e.Handle(from, Event{Ph: PhaseReveal, O: id(9), I: key, S: [32]byte{byte(k)}, NM: true}, n.now)
	}
	total := 0
	for _, b := range e.early {
		total += len(b.commits) + len(b.reveals)
	}
	if total > 2*maxEarly {
		t.Errorf("%d early events kept", total)
	}
	// stored commits of one roll: at most 32
	e.Handle(id(100), Event{Ph: PhaseOpen, I: RollID{200}, N: 6}, n.now)
	for k := 0; k < 100; k++ {
		e.Handle(id(byte(110+k)), Event{Ph: PhaseCommit, O: id(100), I: RollID{200}, H: [32]byte{byte(k)}}, n.now)
	}
	if got := len(e.rolls[rollKey{id(100), RollID{200}}].commits); got > maxStored {
		t.Errorf("%d commits stored", got)
	}
	// ids remembered: at most 64
	for k := 0; k < 300; k++ {
		e.Handle(id(byte(1+k%100)), Event{Ph: PhaseOpen, I: RollID{byte(k), byte(k >> 8), 1}, N: 6}, n.now.Add(time.Duration(k)*time.Minute))
		e.Tick(n.now.Add(time.Duration(k)*time.Minute + time.Hour))
		e.Clear()
	}
	if len(e.seen) > maxSeen {
		t.Errorf("%d ids remembered", len(e.seen))
	}
	// flags: at most 64
	for k := 0; k < 200; k++ {
		e.flag(id(byte(k+1)), true, nil, n.now)
	}
	if len(e.flags) > maxFlags {
		t.Errorf("%d flags kept", len(e.flags))
	}
}

// an open held back past the early events of its own roll is ignored (dice.md section 5.1)
func TestAnOpenHeldBackPastTheEarlyEventsIsIgnored(t *testing.T) {
	n := newNet(t, 1)
	e := n.nodes[0].eng
	o := id(100)
	i := RollID{1}
	e.Handle(id(101), Event{Ph: PhaseCommit, O: o, I: i, H: [32]byte{1}}, n.now)
	e.Handle(o, Event{Ph: PhaseOpen, I: i, N: 6}, n.now.Add(EarlyKeep+time.Second))
	if len(e.rolls) != 0 {
		t.Fatal("an open that came 61 s after the early events of its roll was accepted")
	}
	// within 60 s it is accepted and the early commit is used
	e2 := newNet(t, 1).nodes[0].eng
	e2.Handle(id(101), Event{Ph: PhaseCommit, O: o, I: i, H: [32]byte{1}}, n.now)
	e2.Handle(o, Event{Ph: PhaseOpen, I: i, N: 6}, n.now.Add(50*time.Second))
	if len(e2.rolls) != 1 || len(e2.rolls[rollKey{o, i}].commits) < 1 {
		t.Fatal("an early commit was lost")
	}
}

func TestARollFreesItsSlotWhenItEnds(t *testing.T) {
	n := newNet(t, 3)
	n.run(0, 6)
	if err := n.nodes[0].eng.Open(6, n.now); err != nil {
		t.Fatalf("a finished roll still holds its slot: %v", err)
	}
	n.flush()
	n.nodes[0].eng.Clear()
	if err := n.nodes[0].eng.Open(6, n.now); err != nil {
		t.Fatalf("Clear did not free the slots: %v", err)
	}
}

func TestRerollCountsTheVoidRollsInARow(t *testing.T) {
	n := newNet(t, 4)
	n.drop = func(from, to int, ev Event) bool { return from == 3 && ev.Ph == PhaseReveal }
	n.open(0, 6)
	n.advance(CommitWindow)
	n.advance(RevealWindow)
	n.nodes[0].eng.Clear()
	n.open(1, 6) // a different opener: the count is the room's
	o, _ := last(n.nodes[1].outs, "open")
	if o.Reroll != 1 {
		t.Fatalf("re-roll No. %d, want 1: %+v", o.Reroll, n.nodes[1].outs)
	}
}

// ---- the order of delivery does not matter ---------------------------------------------------------------------

// All the events of a real roll, delivered to a bystander in every order that keeps the order of each sender, give the
// same state and the same result; events that come early are kept, not lost, and nobody is flagged for them.
func TestAnyOrderOfDeliveryGivesTheSameResult(t *testing.T) {
	n := newNet(t, 3)
	n.run(0, 20)
	ref, _ := last(n.nodes[0].outs, "result")
	var evs []sent
	evs = append(evs, n.log...)
	if len(evs) != 1+3+1+3 {
		t.Fatalf("the roll sent %d events", len(evs))
	}
	// per-sender order: the order of each sender's own events in the log
	order := func(p []int) bool {
		pos := map[int]int{}
		for at, k := range p {
			pos[k] = at
		}
		for a := range evs {
			for b := a + 1; b < len(evs); b++ {
				if evs[a].from == evs[b].from && pos[a] > pos[b] {
					return false
				}
			}
		}
		return true
	}
	ids := []ID{n.nodes[0].id, n.nodes[1].id, n.nodes[2].id}
	tried := 0
	perm := make([]int, len(evs))
	for i := range perm {
		perm[i] = i
	}
	var walk func(k int)
	walk = func(k int) {
		if k == len(perm) {
			if !order(perm) {
				return
			}
			tried++
			obs := New(Config{Self: id(200), Ctx: testCtx, Host: &tnode{absent: map[ID]bool{}, fresh: map[ID]bool{}, size: 4, net: &tnet{}},
				Rand: readerOf(rand.New(rand.NewPCG(1, 1)))})
			var outs []Output
			obs.cfg.Out = func(o Output) { outs = append(outs, o) }
			obs.SetParticipating(false)
			now := time.Unix(1_800_000_000, 0)
			for _, at := range perm {
				obs.Handle(ids[evs[at].from], evs[at].ev, now)
			}
			now = now.Add(CommitWindow + time.Second)
			obs.Tick(now)
			now = now.Add(SettleTime + time.Second)
			obs.Tick(now)
			r, ok := last(outs, "result")
			if !ok || r.Value != ref.Value || !r.Verified {
				t.Fatalf("order %v: %+v (reference %d)", perm, outs, ref.Value)
			}
			for _, id := range ids {
				if obs.LeftOut(id, now) {
					t.Fatalf("order %v: an honest participant was flagged", perm)
				}
			}
			return
		}
		for i := k; i < len(perm); i++ {
			perm[k], perm[i] = perm[i], perm[k]
			walk(k + 1)
			perm[k], perm[i] = perm[i], perm[k]
		}
	}
	walk(0)
	if tried < 100 {
		t.Fatalf("only %d orders were tried", tried)
	}
}

func TestACloseBeforeTheOwnWindowEndsIsKeptAndAppliedAtTheEnd(t *testing.T) {
	n := newNet(t, 3)
	o := n.nodes[0]
	n.open(0, 6)
	// the close reaches node 1 at once; the window of node 1 has not ended
	n.advance(CommitWindow - time.Second)
	if _, ok := last(n.nodes[1].outs, "close"); ok {
		t.Fatal("a close cut a window short")
	}
	_ = o
	n.advance(2 * time.Second)
	if _, ok := last(n.nodes[1].outs, "close"); !ok {
		t.Fatalf("the kept close was never applied: %+v", n.nodes[1].outs)
	}
}

func TestTheOpenersCloseListsOnlyWhoIsInTheCall(t *testing.T) {
	n := newNet(t, 4)
	n.open(0, 6)
	n.nodes[0].absent[n.nodes[2].id] = true
	n.advance(CommitWindow)
	n.advance(time.Second)
	n.advance(SettleTime)
	r, ok := last(n.nodes[0].outs, "result")
	if !ok || len(r.Parts) != 3 {
		t.Fatalf("%+v", n.nodes[0].outs)
	}
}
