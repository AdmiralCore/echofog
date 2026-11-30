package relay

import (
	"bytes"
	"encoding/hex"
	"errors"
	"sync"
	"testing"
	"time"
)

// W3 (reach draft §6, threat T1): anyone else who holds a rendezvous secret can register its ID
// under their own node. CONNECT.expect names the node the caller wants; R connects no other one.

const boundDelay = 300 * time.Millisecond

func boundWorld(t *testing.T) *world {
	t.Helper()
	return newWorld(t, ServerConfig{Delay: func() time.Duration { return boundDelay }})
}

func arr(b []byte) (out [32]byte) { copy(out[:], b); return }

// incomingLog records every INCOMING that reaches a node.
type incomingLog struct {
	mu   sync.Mutex
	list []Incoming
}

func watchIncoming(s *side) *incomingLog {
	l := &incomingLog{}
	s.pol = func(in Incoming) bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.list = append(l.list, in)
		return true
	}
	return l
}

func (l *incomingLog) all() []Incoming {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Incoming(nil), l.list...)
}

func mustRegister(t *testing.T, s *side, ids ...[]byte) {
	t.Helper()
	if _, err := s.register(uint32(time.Now().Unix()/86400), ids...); err != nil {
		t.Fatalf("register: %v", err)
	}
}

// dialBound is a rendezvous CONNECT that expects want; a nil want is a client without expect.
func (s *side) dialBound(id []byte, want *side) (*Circuit, error) {
	opt := ConnectOptions{TargetKind: TargetRendezvous}
	if want != nil {
		tag := ExpectTag(arr(id), want.node)
		opt.Expect = tag[:]
	}
	return Dial(s.w.ctx, s.open, s.w.rNode, arr(id), opt)
}

func wantUnavailable(t *testing.T, err error, since time.Time) {
	t.Helper()
	var re *RefusedError
	if !errors.As(err, &re) || re.Reason != ReasonUnavailable {
		t.Fatalf("got %v, want REFUSED unavailable", err)
	}
	if took := time.Since(since); took < boundDelay-20*time.Millisecond || took > boundDelay+400*time.Millisecond {
		t.Fatalf("refused after %v, want about %v (AD20)", took, boundDelay)
	}
}

func takeInbound(t *testing.T, s *side) Inbound {
	t.Helper()
	select {
	case in := <-s.in:
		return in
	case <-time.After(3 * time.Second):
		t.Fatal("no circuit reached the expected node")
		return Inbound{}
	}
}

// The test vector is HMAC-SHA256(rid, "echofog/relay2/expect" ‖ node_id), computed outside Go.
func TestExpectTagVector(t *testing.T) {
	var rid, node [32]byte
	for i := range rid {
		rid[i], node[i] = byte(i), byte(32+i)
	}
	got := ExpectTag(rid, node)
	if h := hex.EncodeToString(got[:]); h != "ea89d68943621bfc1dcea51e597f8c3bdcfb5d95615130338fa1000d814485a8" {
		t.Fatalf("expect tag %s", h)
	}
}

func TestConnectCarriesExpectInField7(t *testing.T) {
	c := Connect{Req: 1, Target: id(1), Mode: ModeStream, Token: make([]byte, 64), TargetKind: TargetRendezvous,
		WantAddr: true, Expect: id(7)}
	b := c.Append(nil)
	if !bytes.HasSuffix(b, append([]byte{0x3a, 32}, id(7)...)) {
		t.Fatalf("expect is not the last field, number 7: %x", b)
	}
	got, err := ParseConnect(b)
	if err != nil || !bytes.Equal(got.Expect, id(7)) {
		t.Fatalf("parse: %x %v", got.Expect, err)
	}
	c.Req = 1<<64 - 1
	if n := len(c.Append(nil)); n > 256 {
		t.Fatalf("the largest CONNECT is %d bytes, the frame allows 256", n)
	}
	short := Connect{Req: 1, Target: id(1), Mode: ModeStream, TargetKind: TargetRendezvous}.Append(nil)
	for name, tail := range map[string][]byte{
		"31 bytes": append([]byte{0x3a, 31}, make([]byte, 31)...),
		"empty":    {0x3a, 0},
		"a varint": {0x38, 1},
	} {
		if _, err := ParseConnect(append(append([]byte(nil), short...), tail...)); !errors.Is(err, ErrMalformed) {
			t.Errorf("expect of %s: %v, want ErrMalformed", name, err)
		}
	}
}

// T1: the squatter registers the ID before the owner does. The call goes to the owner and the
// squatter gets nothing at all, so it learns neither that someone calls nor who.
func TestSquatterWhoRegisteredFirstGetsNothing(t *testing.T) {
	w := boundWorld(t)
	a := w.join(newTNode(t), "10.0.0.1", true)
	squatter := w.join(newTNode(t), "10.0.0.66", false)
	owner := w.join(newTNode(t), "10.0.0.2", false)
	seen := watchIncoming(squatter)
	mustRegister(t, squatter, rid(1))
	mustRegister(t, owner, rid(1))
	for i := 0; i < 2; i++ {
		circ, err := a.dialBound(rid(1), owner)
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		in := takeInbound(t, owner)
		if in.Incoming.CID != circ.CID() {
			t.Fatal("the owner got another circuit")
		}
		_ = circ.Close()
		_ = in.Stream.Close()
	}
	if got := seen.all(); len(got) != 0 {
		t.Fatalf("the squatter got %d INCOMING, source %x", len(got), got[0].Source)
	}
}

// The owner has not registered and only the squatter holds the ID: the same delayed refusal,
// nothing for the squatter.
func TestExpectWithoutItsNodeIsTheUniformRefusal(t *testing.T) {
	w := boundWorld(t)
	a := w.join(newTNode(t), "10.0.0.1", true)
	squatter := w.join(newTNode(t), "10.0.0.66", false)
	owner := w.join(newTNode(t), "10.0.0.2", false) // connected, but has not registered the ID
	seen := watchIncoming(squatter)
	ownerSeen := watchIncoming(owner)
	mustRegister(t, squatter, rid(1))
	for _, id := range [][]byte{rid(1), rid(9)} { // squatted, and unknown
		start := time.Now()
		_, err := a.dialBound(id, owner)
		wantUnavailable(t, err, start)
	}
	if len(seen.all()) != 0 || len(ownerSeen.all()) != 0 {
		t.Fatal("somebody got INCOMING for a refused CONNECT")
	}
	if got := w.activeSlots(); got != 0 {
		t.Fatalf("%d slots still held", got)
	}
}

// A secret more than one other party registered is never served without expect (fail closed).
func TestSharedRendezvousWithoutExpectIsRefused(t *testing.T) {
	w := boundWorld(t)
	a := w.join(newTNode(t), "10.0.0.1", true)
	first := w.join(newTNode(t), "10.0.0.66", false)
	second := w.join(newTNode(t), "10.0.0.2", false)
	s1, s2 := watchIncoming(first), watchIncoming(second)
	mustRegister(t, first, rid(1))
	mustRegister(t, second, rid(1))
	start := time.Now()
	_, err := a.dialBound(rid(1), nil)
	wantUnavailable(t, err, start)
	if len(s1.all())+len(s2.all()) != 0 {
		t.Fatal("a registrant of a shared ID got INCOMING for a CONNECT without expect")
	}
}

// A personal pass has one holder who registers it: a client without expect keeps working, also
// when the caller registered the same ID itself.
func TestPersonalPassWithoutExpectStillWorks(t *testing.T) {
	w := boundWorld(t)
	a := w.join(newTNode(t), "10.0.0.1", true)
	owner := w.join(newTNode(t), "10.0.0.2", false)
	mustRegister(t, a, rid(1))
	mustRegister(t, owner, rid(1))
	circ, err := a.dialBound(rid(1), nil)
	if err != nil {
		t.Fatalf("old client, personal pass: %v", err)
	}
	if in := takeInbound(t, owner); in.Incoming.CID != circ.CID() {
		t.Fatal("wrong circuit")
	}
}

// T1: INCOMING.source names the caller only to the node the caller expected. Without expect no
// registrant has passed that check, so a rendezvous INCOMING carries no source.
func TestRendezvousSourceOnlyForTheExpectedNode(t *testing.T) {
	w := boundWorld(t)
	a := w.join(newTNode(t), "10.0.0.1", true)
	owner := w.join(newTNode(t), "10.0.0.2", false)
	mustRegister(t, owner, rid(1))
	if _, err := a.dialBound(rid(1), nil); err != nil {
		t.Fatal(err)
	}
	if in := takeInbound(t, owner); len(in.Incoming.Source) != 0 {
		t.Fatalf("without expect: source %x", in.Incoming.Source)
	}
	if _, err := a.dialBound(rid(1), owner); err != nil {
		t.Fatal(err)
	}
	if in := takeInbound(t, owner); !bytes.Equal(in.Incoming.Source, a.node[:]) {
		t.Fatalf("with expect: source %x, want the caller", in.Incoming.Source)
	}
}

// T2: at most 2 circuits per (requester, target), by node ID and by rendezvous ID together. The
// third gets the uniform refusal: "limit" would tell that two IDs lead to one node.
func TestAtMostTwoCircuitsPerPair(t *testing.T) {
	w := boundWorld(t)
	a := w.join(newTNode(t), "10.0.0.1", true)
	b := w.join(newTNode(t), "10.0.0.2", true)
	x := w.join(newTNode(t), "10.0.0.3", true)
	mustRegister(t, b, rid(1), rid(2))
	first, err := a.dial(b)
	if err != nil {
		t.Fatal(err)
	}
	firstIn := takeInbound(t, b)
	if _, err := a.dialBound(rid(1), b); err != nil {
		t.Fatal(err)
	}
	takeInbound(t, b)
	for name, dial := range map[string]func() error{
		"by node ID":                    func() error { _, e := a.dial(b); return e },
		"by another rendezvous ID":      func() error { _, e := a.dialBound(rid(2), b); return e },
		"by a rendezvous ID, no expect": func() error { _, e := a.dialBound(rid(2), nil); return e },
		"by node ID as a signal circuit": func() error {
			_, e := Dial(w.ctx, a.open, w.rNode, b.node, ConnectOptions{Mode: ModeSignal})
			return e
		},
	} {
		t.Log(name)
		start := time.Now()
		wantUnavailable(t, dial(), start)
	}
	if got := w.activeSlots(); got != 2 {
		t.Fatalf("slots held after refusals: %d, want 2", got)
	}
	// Another requester and the other direction are other pairs.
	if _, err := x.dial(b); err != nil {
		t.Fatalf("another requester: %v", err)
	}
	takeInbound(t, b)
	if _, err := b.dial(a); err != nil {
		t.Fatalf("the other direction: %v", err)
	}
	takeInbound(t, a)
	// A circuit that ends gives its place back.
	_ = first.Close()
	_ = firstIn.Stream.Close()
	waitFor(t, func() bool { return w.srv.ActiveCircuits() == 3 })
	if _, err := a.dial(b); err != nil {
		t.Fatalf("after one circuit ended: %v", err)
	}
}

// The pair limit holds for CONNECTs that arrive together.
func TestPairLimitUnderParallelConnects(t *testing.T) {
	w := boundWorld(t)
	a := w.join(newTNode(t), "10.0.0.1", true)
	b := w.join(newTNode(t), "10.0.0.2", true)
	var mu sync.Mutex
	ok := 0
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := a.dial(b); err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ok != 2 {
		t.Fatalf("%d circuits between one pair, want 2", ok)
	}
}

// dayIDs returns n IDs of one day, numbered from.
func dayIDs(day byte, from, n int) [][]byte {
	out := make([][]byte, n)
	for i := range out {
		b := make([]byte, 32)
		b[0], b[1], b[2], b[31] = day, byte(from+i), byte((from+i)>>8), 0xBB
		out[i] = b
	}
	return out
}

func (w *world) holds(s *side, id []byte) bool {
	w.srv.mu.Lock()
	defer w.srv.mu.Unlock()
	for _, n := range w.srv.rdv[arr(id)] {
		if n == s.node {
			return true
		}
	}
	return false
}

func regWorld(t *testing.T, limit int) (*world, *fakeClock, *side) {
	t.Helper()
	clk := newFakeClock(dayStart(testDay))
	w := newWorld(t, ServerConfig{Clock: clk, Limits: Limits{MaxRendezvous: limit}})
	return w, clk, w.join(newTNode(t), "10.0.0.2", false)
}

// T13: secrets rotate through a day. There is no frame that removes an ID; an ID the node stopped
// naming in its later REGISTERs gives its slot up when the node needs it.
func TestRotationsDoNotFillTheNodesSlots(t *testing.T) {
	w, clk, b := regWorld(t, 0)
	const secrets = 128
	live := make([]int, secrets)
	for i := range live {
		live[i] = i
	}
	set := func(day byte) [][]byte {
		var out [][]byte
		for _, s := range live {
			out = append(out, dayIDs(day, s, 1)[0])
		}
		return out
	}
	next := secrets
	for round := 0; round < 40; round++ {
		for k := 0; k < 4; k++ { // four secrets are replaced
			live[(round*4+k)%secrets] = next
			next++
		}
		if _, err := b.register(testDay, set(1)...); err != nil {
			t.Fatalf("round %d, today: %v", round, err)
		}
		n, err := b.register(testDay+1, set(2)...)
		if err != nil || n != 2*secrets {
			t.Fatalf("round %d, tomorrow: count %d, %v", round, n, err)
		}
		for _, id := range append(set(1), set(2)...) {
			if !w.holds(b, id) {
				t.Fatalf("round %d: R dropped an ID the node still names", round)
			}
		}
		clk.Advance(time.Minute)
	}
}

// Tomorrow's IDs may come later than today's: stale IDs of today make room for them.
func TestStaleIDsOfTheOtherDayMakeRoom(t *testing.T) {
	w, clk, b := regWorld(t, 4)
	if _, err := b.register(testDay, dayIDs(1, 0, 4)...); err != nil {
		t.Fatal(err)
	}
	clk.Advance(time.Minute)
	if _, err := b.register(testDay, dayIDs(1, 0, 2)...); err != nil {
		t.Fatal(err)
	}
	clk.Advance(time.Minute)
	if n, err := b.register(testDay+1, dayIDs(2, 0, 2)...); err != nil || n != 4 {
		t.Fatalf("tomorrow after a revocation: count %d, %v", n, err)
	}
	for _, id := range append(dayIDs(1, 0, 2), dayIDs(2, 0, 2)...) {
		if !w.holds(b, id) {
			t.Fatal("a named ID was dropped")
		}
	}
	if w.holds(b, dayIDs(1, 2, 1)[0]) || w.holds(b, dayIDs(1, 3, 1)[0]) {
		t.Fatal("the revoked IDs are still held")
	}
}

// Only as many go as are needed, the longest unnamed first; and the node still owns its slots when
// the last one was replaced.
func TestOnlyTheOldestStaleIDGoes(t *testing.T) {
	w, clk, b := regWorld(t, 3)
	for i := 0; i < 3; i++ {
		if _, err := b.register(testDay, dayIDs(1, i, 1)...); err != nil {
			t.Fatal(err)
		}
		clk.Advance(time.Minute)
	}
	if n, err := b.register(testDay, dayIDs(1, 10, 1)...); err != nil || n != 3 {
		t.Fatalf("count %d, %v", n, err)
	}
	if w.holds(b, dayIDs(1, 0, 1)[0]) || !w.holds(b, dayIDs(1, 1, 1)[0]) || !w.holds(b, dayIDs(1, 2, 1)[0]) {
		t.Fatal("the ID dropped is not the one unnamed longest")
	}

	w2, clk2, c := regWorld(t, 1)
	for i := 0; i < 3; i++ {
		if n, err := c.register(testDay, dayIDs(1, i, 1)...); err != nil || n != 1 {
			t.Fatalf("one slot, step %d: count %d, %v", i, n, err)
		}
		clk2.Advance(time.Minute)
	}
	if w2.holds(c, dayIDs(1, 1, 1)[0]) || !w2.holds(c, dayIDs(1, 2, 1)[0]) {
		t.Fatal("one slot does not hold the last ID only")
	}
}

// IDs named a moment ago (the frames of one registration round) and the set of a day the node never
// replaced are not taken: the node is told it is full, as before, and loses nothing.
func TestNamedIDsAreNeverDropped(t *testing.T) {
	w, clk, b := regWorld(t, 4)
	if _, err := b.register(testDay, dayIDs(1, 0, 2)...); err != nil {
		t.Fatal(err)
	}
	clk.Advance(time.Second)
	if _, err := b.register(testDay, dayIDs(1, 2, 2)...); err != nil {
		t.Fatal(err)
	}
	clk.Advance(time.Second)
	if _, err := b.register(testDay, dayIDs(1, 4, 1)...); err == nil {
		t.Fatal("a fifth ID was taken")
	}
	if _, err := b.register(testDay+1, dayIDs(2, 0, 1)...); err == nil {
		t.Fatal("a fifth ID of tomorrow was taken")
	}
	// However long the node says nothing, its latest round of a day stays.
	clk.Advance(time.Hour)
	if _, err := b.register(testDay, dayIDs(1, 0, 4)...); err != nil {
		t.Fatal(err)
	}
	clk.Advance(time.Hour)
	if _, err := b.register(testDay+1, dayIDs(2, 0, 1)...); err == nil {
		t.Fatal("an ID of the latest round of today was taken for tomorrow")
	}
	for _, id := range dayIDs(1, 0, 4) {
		if !w.holds(b, id) {
			t.Fatal("an ID of the latest round was dropped")
		}
	}
}
