package convlog

import (
	"bytes"
	"crypto/ed25519"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/storage"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// WANT-RANGES (services.md §11.4): a space of thousands of authors is caught up by requests about parts of it.

// mapStore is the storage of a log in a map: thousands of authors need no database each.
type mapStore struct{ m map[string][]byte }

func (s mapStore) Set(k, v []byte) error { s.m[string(k)] = bytes.Clone(v); return nil }
func (s mapStore) Get(k []byte) ([]byte, error) {
	if v, ok := s.m[string(k)]; ok {
		return bytes.Clone(v), nil
	}
	return nil, fmt.Errorf("not found")
}
func (s mapStore) Delete(k []byte) error { delete(s.m, string(k)); return nil }
func (s mapStore) Exists(k []byte) bool  { _, ok := s.m[string(k)]; return ok }
func (s mapStore) Close()                {}
func (s mapStore) FindValues(prefix []byte, limit int) ([]storage.Entry, error) {
	return s.FindValuesSeek(prefix, prefix, limit)
}
func (s mapStore) FindValuesSeek(prefix, start []byte, limit int) ([]storage.Entry, error) {
	var keys []string
	for k := range s.m {
		if strings.HasPrefix(k, string(prefix)) && k >= string(start) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var out []storage.Entry
	for _, k := range keys {
		if limit > 0 && len(out) == limit {
			break
		}
		out = append(out, storage.Entry{Key: []byte(k), Value: bytes.Clone(s.m[k])})
	}
	return out, nil
}

// space is a group with many authors: two events of each.
type space struct {
	c             Conv
	first, second [][]byte
	a, b          account
	full, behind  *Log
	clock         time.Time
}

// openRules: whoever wrote is a member who may write.
type openRules []account

func (openRules) Current(Conv, types.PeerID) Rights {
	return Rights{Member: true, Send: true, Media: true, Links: true}
}
func (openRules) Founder(Conv) (types.PeerID, bool) { return types.PeerID{}, false }
func (openRules) Role(string) (Role, bool)          { return Role{}, false }
func (openRules) DefaultRole(Conv) string           { return "" }

func newSpace(t *testing.T, authors, behindHasFirst int) *space {
	t.Helper()
	s := &space{c: Group("big"), a: newAccount(t), b: newAccount(t), clock: time.Unix(1_800_000_000, 0)}
	mk := func(a account) *Log {
		l := New(mapStore{map[string][]byte{}}, a.pub, func(x []byte) ([]byte, error) { return ed25519.Sign(a.priv, x), nil })
		l.now = func() time.Time { return s.clock }
		return l
	}
	s.full, s.behind = mk(s.a), mk(s.b)
	writers := []account{s.a, s.b}
	for len(writers) < authors {
		writers = append(writers, newAccount(t))
	}
	rules := openRules(writers)
	s.full.SetGroupRules(rules)
	s.behind.SetGroupRules(rules)
	for i, w := range writers {
		l := mk(w)
		l.SetGroupRules(rules)
		one, _ := mustF(t)(l.AppendMessage(s.c, "one", 0, "", EventID{}, EventID{}))
		two, _ := mustF(t)(l.AppendMessage(s.c, "two", 0, "", EventID{}, EventID{}))
		ingest(t, s.full, s.c, one, two)
		if i < behindHasFirst {
			ingest(t, s.behind, s.c, one)
		}
		s.first, s.second = append(s.first, one), append(s.second, two)
	}
	return s
}

// exchange carries what asker and the other send each other until nothing is left, and returns what was sent by each.
func (s *space) exchange(t *testing.T, asker, other *Log) (fromAsker, fromOther []*Sync) {
	t.Helper()
	groups := func(id ConvID) (Conv, bool) { return s.c, id == s.c.ID }
	type msg struct {
		to *Log
		m  *Sync
	}
	queue := []msg{{other, asker.Ask(s.c)}}
	for n := 0; len(queue) > 0; n++ {
		if n > 400 {
			t.Fatal("the exchange does not end")
		}
		x := queue[0]
		queue = queue[1:]
		from := asker
		if x.to == asker {
			from = other
		}
		raw, err := EncodeSync(x.m)
		if err != nil {
			t.Fatal(err)
		}
		if x.m.GetEvents() == nil && len(raw) > 16<<10 {
			t.Fatalf("a message of a comparison of %d bytes (%T)", len(raw), x.m.M)
		}
		if from == asker {
			fromAsker = append(fromAsker, x.m)
		} else {
			fromOther = append(fromOther, x.m)
		}
		s.clock = s.clock.Add(time.Second) // the rate of requests is kept
		for _, r := range x.to.HandleSync(from.self, x.m, groups) {
			queue = append(queue, msg{from, r})
		}
	}
	return fromAsker, fromOther
}

func (s *space) caughtUp() bool { return bytes.Equal(s.full.Digest(s.c), s.behind.Digest(s.c)) }

func TestAMemberBehindInAThousandAndTwoThousandAuthorsCatchesUp(t *testing.T) {
	for _, n := range []int{1000, 2000} {
		s := newSpace(t, n, n/2) // half the authors it knows by their first event, the others not at all
		rounds := 0
		for ; rounds < 12 && !s.caughtUp(); rounds++ {
			s.exchange(t, s.behind, s.full)
		}
		if !s.caughtUp() {
			t.Fatalf("%d authors: not caught up in %d comparisons", n, rounds)
		}
		t.Logf("%d authors: %d comparisons", n, rounds)
	}
}

// one bucket of authors differs: only it is asked for
func TestOnlyTheBucketThatDiffersIsAskedFor(t *testing.T) {
	s := newSpace(t, 1000, 1000)
	for i, two := range s.second {
		if i != 700 {
			ingest(t, s.behind, s.c, two)
		}
	}
	e, _, err := Decode(s.second[700])
	if err != nil {
		t.Fatal(err)
	}
	id := AuthorID(e)
	author := []byte(id[:])
	fromBehind, _ := s.exchange(t, s.behind, s.full)
	if !s.caughtUp() {
		t.Fatal("not caught up")
	}
	wants, named := 0, 0
	for _, m := range fromBehind {
		if w := m.GetWant(); w != nil {
			wants++
			named += len(w.Have)
			if bytes.Compare(author, w.From) < 0 || (len(w.To) > 0 && bytes.Compare(author, w.To) >= 0) || (len(w.From) == 0 && len(w.To) == 0) {
				t.Fatalf("asked about %x..%x, the difference is at %x", w.From, w.To, author[:2])
			}
		}
	}
	if wants != 1 || named > 40 {
		t.Fatalf("%d requests naming %d authors", wants, named)
	}
}

// a small log is compared as before: one Want, with no range and no buckets
func TestASmallLogIsAskedForWhole(t *testing.T) {
	s := newSpace(t, 50, 20)
	fromBehind, _ := s.exchange(t, s.behind, s.full)
	w := fromBehind[0].GetWant()
	if w == nil || len(w.From)+len(w.To) != 0 || !s.caughtUp() {
		t.Fatalf("first message %T, caught up %v", fromBehind[0].M, s.caughtUp())
	}
}

// a Want about a range of authors brings events of those authors only, and its pages say the range
func TestAWantAboutARangeIsAnsweredWithinIt(t *testing.T) {
	s := newSpace(t, 80, 0)
	from, to := []byte{0x40}, []byte{0x80}
	want := &Sync{M: &Sync_Want{Want: &Want{Conv: s.c.ID[:], From: from, To: to}}}
	got := 0
	for _, a := range s.full.HandleSync(s.b.id, want, func(ConvID) (Conv, bool) { return s.c, true }) {
		ev := a.GetEvents()
		if !bytes.Equal(ev.From, from) || !bytes.Equal(ev.To, to) {
			t.Fatalf("a page of %x..%x", ev.From, ev.To)
		}
		for _, raw := range ev.Events {
			e, _, err := Decode(raw)
			if err != nil {
				t.Fatal(err)
			}
			if id := AuthorID(e); !(authorRange{from, to}).has(id[:]) {
				t.Fatalf("an event of %x outside the range asked", id[:2])
			}
			got++
		}
	}
	if got == 0 {
		t.Fatal("nothing of the range")
	}
}

// an unconfirmed tombstone is asked for again in a large log too: its bucket differs, and only the full copy ends it
func TestABareTombstoneIsAskedForAgainInALargeLog(t *testing.T) {
	s := newSpace(t, 600, 600)
	for _, two := range s.second {
		ingest(t, s.behind, s.c, two)
	}
	msg, id := mustF(t)(s.full.AppendMessage(s.c, "hello", 0, "", EventID{}, EventID{}))
	edit, _ := mustF(t)(s.full.AppendEdit(s.c, id, "other"))
	ingest(t, s.behind, s.c, msg, tombstoneOf(t, edit))
	if !s.behind.Large(s.c) || s.caughtUp() {
		t.Fatalf("large %v, caught up %v", s.behind.Large(s.c), s.caughtUp())
	}
	s.exchange(t, s.behind, s.full)
	if m, _ := s.behind.Meta(s.c); len(m.Bare) != 0 || !s.caughtUp() {
		t.Fatalf("marks %v, caught up %v", m.Bare, s.caughtUp())
	}
}
