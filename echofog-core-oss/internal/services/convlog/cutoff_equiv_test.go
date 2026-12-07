package convlog

import (
	"encoding/binary"
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"testing"

	"github.com/echofog/echofog-core/pkg/api/types"
)

// wholeChains is how the cuts answered before the index: a past held as the set of all its hashes, and
// a chain walked back to the admission. It is what the index is held against.
type wholeChains struct{}

type wholeSet map[chainHash]bool

func (s wholeSet) has(h chainHash) bool { return s[h] }

func (wholeChains) past(m *members, target types.PeerID, seen []chainHash) chainSet {
	past := wholeSet{}
	for _, h := range seen {
		for h != (chainHash{}) && !past[h] {
			past[h] = true
			prev, ok := m.prevOf(target, h)
			if !ok {
				break
			}
			h = prev
		}
	}
	return past
}

func (wholeChains) reaches(m *members, target types.PeerID, h, join chainHash) bool {
	for h != (chainHash{}) {
		if h == join {
			return true
		}
		prev, ok := m.prevOf(target, h)
		if !ok {
			return false
		}
		h = prev
	}
	return false
}

type signedEvent struct {
	a    account
	g    signedAt
	at   pos
	ev   *memberEv // nil for a message
	late bool      // its link is not there until later
}

// randomHistory is what a few accounts could sign in any order: leaving and coming back, removals,
// bans, admissions and role changes, naming whatever of the target the actor happened to see, on
// chains that go on, fork or start over, placed in the log with concurrent clocks.
func randomHistory(t *testing.T, r *rand.Rand) (account, []account, []signedEvent) {
	f := newAccount(t)
	people := []account{f, newAccount(t), newAccount(t), newAccount(t), newAccount(t)}
	var out []signedEvent
	own, admissions := map[types.PeerID][]chainHash{}, map[types.PeerID][]chainHash{}
	n := uint64(0)
	hash := func() chainHash {
		n++
		var h chainHash
		binary.BigEndian.PutUint64(h[:], n)
		return h
	}
	pick := func(of []chainHash) chainHash { return of[r.Intn(len(of))] }
	sign := func(a account, b *MemberBody) {
		h := hash()
		var prev chainHash
		if mine := own[a.id]; len(mine) > 0 {
			switch k := r.Intn(12); {
			case k == 0: // a new chain
			case k <= 2: // a fork from an older event
				prev = pick(mine)
			default:
				prev = mine[len(mine)-1]
			}
		}
		if let := admissions[a.id]; len(let) > 0 && r.Intn(5) == 0 {
			prev = let[len(let)-1] // goes on from the admission that let them in
		}
		// the order of the log runs with the order of signing only roughly: concurrent branches mix
		at := pos{uint64(10 + len(out)/2 + r.Intn(7)), fmt.Sprintf("%016x", n)}
		s := signedEvent{a: a, g: signedAt{h, prev}, at: at, late: r.Intn(10) == 0}
		if b != nil {
			s.ev = &memberEv{at: at, author: a.id, body: b, hash: h, prev: prev}
		}
		own[a.id] = append(own[a.id], h)
		if b != nil && b.Action == MemberJoin {
			if id, ok := pubToID(b.Member); ok && id != a.id {
				admissions[id] = append(admissions[id], h)
			}
		}
		out = append(out, s)
	}
	seen := func(target account) [][]byte {
		mine := own[target.id]
		var hs []chainHash
		for range r.Intn(3) {
			if len(mine) > 0 {
				if r.Intn(3) == 0 {
					hs = append(hs, pick(mine))
				} else {
					hs = append(hs, mine[len(mine)-1])
				}
			}
		}
		switch r.Intn(15) {
		case 0:
			hs = append(hs, hash()) // an event nobody holds
		case 1:
			if other := own[people[r.Intn(len(people))].id]; len(other) > 0 {
				hs = append(hs, pick(other)) // another author's
			}
		}
		var b [][]byte
		for _, h := range hs {
			b = append(b, append([]byte(nil), h[:]...))
		}
		return b
	}
	h := hash()
	first := memberEv{at: pos{1, "roster"}, author: f.id, hash: h,
		body: roster(f, "owner", people[1], "admin", people[2], "moderator", people[3], "member", people[4], "member")}
	out = append(out, signedEvent{a: f, g: signedAt{hash: h}, at: first.at, ev: &first})
	own[f.id] = []chainHash{h}
	for range 20 + r.Intn(100) {
		a := people[r.Intn(len(people))]
		if r.Intn(3) == 0 {
			a = people[3] // one who comes and goes
		}
		who := people[1+r.Intn(len(people)-1)]
		boss := people[r.Intn(3)]
		switch r.Intn(10) {
		case 0, 1, 2:
			sign(a, nil)
		case 3:
			sign(a, &MemberBody{Action: MemberRemove, Member: a.pub, Seen: seen(a)})
		case 4, 5:
			sign(a, &MemberBody{Action: MemberJoin, Member: a.pub})
		case 6:
			sign(boss, &MemberBody{Action: MemberJoin, Member: who.pub})
		case 7:
			sign(boss, &MemberBody{Action: MemberRemove, Member: who.pub, Seen: seen(who)})
		case 8:
			act := MemberBan
			if r.Intn(2) == 0 {
				act = MemberUnban
			}
			sign(boss, &MemberBody{Action: act, Member: who.pub, Seen: seen(who)})
		case 9:
			role := []string{"subscriber", "member", "moderator", "admin"}[r.Intn(4)]
			sign(boss, &MemberBody{Action: MemberRole, Member: who.pub, Role: role, Seen: seen(who)})
		}
	}
	return f, people, out
}

type decisions struct{ fell, cut, kept, demoted int }

// same holds the two copies of one history against each other: every decision of what counts.
func same(t *testing.T, where string, got, want *synth, people []account, events []signedEvent, n *decisions) {
	t.Helper()
	a, b := got.m.excluded(got.rules, got.c), want.m.excluded(want.rules, want.c)
	if !maps.Equal(a, b) {
		t.Fatalf("%s: fallen events differ: %v, before the index %v", where, a, b)
	}
	n.fell += len(b)
	for _, e := range events {
		for _, kind := range []uint32{KindMsg, KindMember} { // own content, and what changes others
			x := got.m.cutOff(got.rules, got.c, e.a.id, e.g, e.at, kind, 0)
			y := want.m.cutOff(want.rules, want.c, e.a.id, e.g, e.at, kind, 0)
			if x != y {
				t.Fatalf("%s: event at %v of kind %d: cut off %v, before the index %v", where, e.at, kind, x, y)
			}
			if y {
				n.cut++
			} else {
				n.kept++
			}
		}
	}
	k, w := got.m.cutsNow(got.rules, got.c), want.m.cutsNow(want.rules, want.c)
	if len(k) != len(w) {
		t.Fatalf("%s: %d cuts, before the index %d", where, len(k), len(w))
	}
	for i := range w {
		if w[i].demotion {
			n.demoted++
		}
		// the admissions of a cut: every allowed one of its target after it
		var joins []memberRef
		excl := got.m.excluded(got.rules, got.c)
		got.m.replay(got.rules, got.c, excl, got.m.rosterIndex(got.rules, got.c, excl), func(memberEv, *memberState) {}, func(ev memberEv, allowed bool) {
			if id, ok := pubToID(ev.body.Member); ok && allowed && ev.body.Action == MemberJoin && id == k[i].target && k[i].at.less(ev.at) {
				joins = append(joins, memberRef{ev.hash, ev.at})
			}
		})
		if !slices.Equal(k[i].joins, joins) {
			t.Fatalf("%s: cut %d: admissions %v, want %v", where, i, k[i].joins, joins)
		}
		for _, e := range events {
			if x, y := k[i].past.has(e.g.hash), w[i].past.has(e.g.hash); x != y {
				t.Fatalf("%s: cut %d: %v in its past %v, before the index %v", where, i, e.at, x, y)
			}
		}
	}
	// every chain against every event of the same author and every admission of theirs by another
	for _, p := range people {
		for _, from := range events {
			if from.a.id != p.id {
				continue
			}
			for _, join := range events {
				admits := join.ev != nil && join.ev.body.Action == MemberJoin && string(join.ev.body.Member) == string(p.pub)
				if join.a.id != p.id && !admits {
					continue
				}
				x := got.m.reaches(p.id, from.g.hash, join.g.hash)
				y := want.m.reaches(p.id, from.g.hash, join.g.hash)
				if x != y {
					t.Fatalf("%s: from %v to %v: reaches %v, before the index %v", where, from.at, join.at, x, y)
				}
			}
		}
	}
}

// The index changes nothing about what counts: on random histories, taken in any order, with links
// that arrive late, it decides as the whole sets did.
func TestCutoffIndexDecidesAsTheWholePasts(t *testing.T) {
	var n decisions
	for seed := range 200 {
		r := rand.New(rand.NewSource(int64(seed)))
		f, people, events := randomHistory(t, r)
		got, want := newSynth(f), newSynth(f)
		want.m.ref = wholeChains{}
		both := []*synth{got, want}
		give := func(e signedEvent) {
			for _, s := range both {
				s.m.links[e.g.hash] = link{hash: e.g.hash, prev: e.g.prev, author: e.a.id}
			}
		}
		order := r.Perm(len(events))
		var missing, there []signedEvent
		for i, j := range order {
			e := events[j]
			there = append(there, e)
			if e.late {
				missing = append(missing, e)
			} else {
				give(e)
			}
			if e.ev != nil {
				for _, s := range both {
					s.m.add(*e.ev)
				}
			}
			if i%25 == 24 {
				same(t, fmt.Sprintf("seed %d after %d events", seed, i+1), got, want, people, there, &n)
			}
		}
		same(t, fmt.Sprintf("seed %d", seed), got, want, people, events, &n)
		// the missing links arrive one at a time and nothing says so: what is cached stays as the two
		// had it, and what is walked anew finds them
		for i, e := range missing {
			if i == 0 {
				// first as the event being applied, which is taken back
				for _, s := range both {
					s.m.note(link{hash: e.g.hash, prev: e.g.prev, author: e.a.id})
				}
				same(t, fmt.Sprintf("seed %d noting %v", seed, e.at), got, want, people, events, &n)
				for _, s := range both {
					s.m.release()
				}
				same(t, fmt.Sprintf("seed %d released %v", seed, e.at), got, want, people, events, &n)
			}
			give(e)
			same(t, fmt.Sprintf("seed %d with %v there", seed, e.at), got, want, people, events, &n)
		}
		for _, s := range both {
			s.m.invalidate()
		}
		same(t, fmt.Sprintf("seed %d computed anew", seed), got, want, people, events, &n)
	}
	t.Logf("decisions: %d events fallen, %d cut off, %d counted, %d demotions", n.fell, n.cut, n.kept, n.demoted)
	if n.fell == 0 || n.cut == 0 || n.kept == 0 || n.demoted == 0 {
		t.Fatalf("the histories did not exercise the cuts: %+v", n)
	}
}
