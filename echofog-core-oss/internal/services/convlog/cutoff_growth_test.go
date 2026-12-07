package convlog

import (
	"encoding/binary"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/echofog/echofog-core/pkg/api/types"
)

// synth is a membership history put together without signatures or storage: what the cut-offs look at
// is each event's place in the log, its author's chain and what it does.
type synth struct {
	m     *members
	rules testRules
	c     Conv
	n     uint64
	head  map[types.PeerID]chainHash
}

func newSynth(founder account) *synth {
	return &synth{m: &members{links: map[chainHash]link{}}, rules: testRules{founder: founder.id}, c: Group("g-synth"),
		head: map[types.PeerID]chainHash{}}
}

// sign makes a's next event after prev: its hash, its link and its place in the log's order.
func (s *synth) sign(a account, prev chainHash) (signedAt, pos) {
	s.n++
	var h chainHash
	binary.BigEndian.PutUint64(h[:], s.n)
	s.m.links[h] = link{hash: h, prev: prev, author: a.id}
	s.head[a.id] = h
	return signedAt{h, prev}, pos{s.n, fmt.Sprintf("%016x", s.n)}
}

// next is a's next event on the chain it is on.
func (s *synth) next(a account) (signedAt, pos) { return s.sign(a, s.head[a.id]) }

func (s *synth) member(a account, b *MemberBody) memberEv {
	g, at := s.next(a)
	ev := memberEv{at: at, author: a.id, body: b, hash: g.hash, prev: g.prev}
	s.m.add(ev)
	return ev
}

func liveBytes() int64 {
	for range 3 {
		runtime.GC()
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return int64(ms.HeapAlloc)
}

// cycles has one member write, leave and come back n times, then weighs everything the member wrote, as
// a rebuild of the group does. It returns the bytes the cut-offs hold afterwards and the time it took.
func cycles(t *testing.T, n int) (int64, time.Duration) {
	t.Helper()
	f, x := newAccount(t), newAccount(t)
	s := newSynth(f)
	s.member(f, roster(f, "owner", x, "member"))
	type said struct {
		g  signedAt
		at pos
	}
	var msgs []said
	for range n {
		g, at := s.next(x)
		msgs = append(msgs, said{g, at})
		s.member(x, &MemberBody{Action: MemberRemove, Member: x.pub})
		s.member(x, &MemberBody{Action: MemberJoin, Member: x.pub})
	}
	before := liveBytes()
	start := time.Now()
	cuts := s.m.cutsNow(s.rules, s.c)
	for i, w := range msgs {
		if s.m.cutOff(s.rules, s.c, x.id, w.g, w.at, KindMsg, 0) {
			t.Fatalf("message %d of %d does not count", i, n)
		}
	}
	took := time.Since(start)
	held := liveBytes() - before
	if len(cuts) != n || len(s.m.excluded(s.rules, s.c)) != 0 {
		t.Fatalf("%d cuts of %d, %d events fell", len(cuts), n, len(s.m.excluded(s.rules, s.c)))
	}
	runtime.KeepAlive(s)
	return held, took
}

// What the cut-offs of one member's leavings hold grows with the member's history, not with its square.
func TestCutoffsOfManyLeavingsGrowLinearly(t *testing.T) {
	held := map[int]int64{}
	for _, n := range []int{10, 100, 500} {
		b, took := cycles(t, n)
		held[n] = b
		t.Logf("N=%3d: held %7d KB, weighed in %v", n, b>>10, took)
	}
	// five times the history: linear holds about five times as much, quadratic about twenty five
	if held[500] > 10*max(held[100], 32<<10) {
		t.Fatalf("N=500 holds %d KB, N=100 %d KB: more than linear", held[500]>>10, held[100]>>10)
	}
}
