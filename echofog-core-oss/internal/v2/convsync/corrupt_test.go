package convsync

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/dgraph-io/badger/v4"
	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/secret"
	"github.com/echofog/echofog-core/internal/v2/store"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// spoilt is a real store on disk that the test closes, damages behind its back and opens again.
type spoilt struct {
	t   *testing.T
	dir string
	sk  *secret.Value
	ids *store.IDs
	st  *store.Store
}

func newSpoilt(t *testing.T) *spoilt {
	t.Helper()
	key := make([]byte, 32)
	key[0] = 11
	s := &spoilt{t: t, dir: filepath.Join(t.TempDir(), "v2"), sk: secret.New(key)}
	ids, err := store.NewIDs(s.sk)
	if err != nil {
		t.Fatal(err)
	}
	s.ids = ids
	s.open()
	t.Cleanup(func() { s.close(); ids.Close(); s.sk.Destroy() })
	return s
}

func (s *spoilt) open() {
	st, err := store.Open(store.Options{Dir: s.dir, Key: s.sk})
	if err != nil {
		s.t.Fatal(err)
	}
	s.st = st
}

func (s *spoilt) close() {
	if s.st != nil {
		_ = s.st.Close()
		s.st = nil
	}
}

func (s *spoilt) kv() store.KV { return s.st.Store("v2/app/convs") }

// damage is a failed disk write as a power cut leaves it: the value is cut and the store was not closed.
func (s *spoilt) damage(match func(key []byte) bool) {
	s.t.Helper()
	s.cut(match)
	s.close()
	if err := os.WriteFile(filepath.Join(s.dir, "unclean"), nil, 0o600); err != nil {
		s.t.Fatal(err)
	}
	s.open()
}

// cut cuts the stored value of the first record match accepts after a clean stop, and opens the store again.
func (s *spoilt) cut(match func(key []byte) bool) {
	s.t.Helper()
	s.close()
	o := badger.DefaultOptions(s.dir)
	o.Logger = nil
	db, err := badger.Open(o)
	if err != nil {
		s.t.Fatal(err)
	}
	var key, val []byte
	err = db.View(func(txn *badger.Txn) error {
		it := txn.NewIterator(badger.DefaultIteratorOptions)
		defer it.Close()
		for it.Rewind(); it.Valid(); it.Next() {
			if match(it.Item().Key()) {
				key = it.Item().KeyCopy(nil)
				v, err := it.Item().ValueCopy(nil)
				val = v
				return err
			}
		}
		return nil
	})
	if err == nil && key != nil {
		err = db.Update(func(txn *badger.Txn) error { return txn.Set(key, val[:len(val)-3]) })
	}
	if cerr := db.Close(); err == nil {
		err = cerr
	}
	if err != nil || key == nil {
		s.t.Fatalf("nothing damaged: %v", err)
	}
	s.open()
}

func eventNo(seq uint64) func([]byte) bool {
	tail := binary.BigEndian.AppendUint64(nil, seq)
	return func(k []byte) bool {
		return bytes.Contains(k, []byte("v2/app/convs")) && bytes.Contains(k, []byte("cl/e/")) && bytes.HasSuffix(k, tail)
	}
}

func under(prefix string) func([]byte) bool {
	return func(k []byte) bool { return bytes.Contains(k, []byte(prefix)) }
}

const talk = 500

// twoSides is a writer with talk messages and a reader who holds all of them in the store that gets damaged.
func twoSides(t *testing.T) (s *spoilt, src *convlog.Log, a, b who, raws [][]byte) {
	t.Helper()
	a, b = newWho(t), newWho(t)
	s = newSpoilt(t)
	src = logOn(s.st.Store("writer"), s.ids, a)
	c, cb := convlog.DM(a.id(), b.id()), convlog.DM(b.id(), a.id())
	l := logOn(s.kv(), s.ids, b)
	for i := 0; i < talk; i++ {
		raw, _, err := src.AppendMessage(c, "hello", 0, "", convlog.EventID{}, convlog.EventID{})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := l.Ingest(cb, raw); err != nil {
			t.Fatal(err)
		}
		raws = append(raws, raw)
	}
	return s, src, a, b, raws
}

func shown(t *testing.T, l *convlog.Log, c convlog.Conv) int {
	t.Helper()
	n, cursor := 0, ""
	for {
		msgs, next, err := l.History(c, cursor, 500)
		if err != nil {
			t.Fatalf("history: %v", err)
		}
		n += len(msgs)
		if next == "" {
			return n
		}
		cursor = next
	}
}

// exchange runs the sync from first to the other side and back until both are quiet.
func exchange(from, to *convlog.Log, fromID, toID types.PeerID, first []*convlog.Sync) {
	queue := first
	for i := 0; len(queue) > 0 && i < 20; i++ {
		var back []*convlog.Sync
		for _, m := range queue {
			back = append(back, to.HandleSync(fromID, m, nil)...)
		}
		queue = back
		from, to, fromID, toID = to, from, toID, fromID
	}
}

// resync opens the sync as a connection does and asserts the reader is whole again.
func resync(t *testing.T, l, src *convlog.Log, a, b who) {
	t.Helper()
	cb := convlog.DM(b.id(), a.id())
	// each side greets the other, as on a new connection
	exchange(src, l, a.id(), b.id(), []*convlog.Sync{src.Hello([]convlog.Conv{convlog.DM(a.id(), b.id())})})
	exchange(l, src, b.id(), a.id(), []*convlog.Sync{l.Hello([]convlog.Conv{cb})})
	m, _ := l.Meta(cb)
	if n := shown(t, l, cb); n != talk || len(m.Forks) != 0 || len(m.ChainForks) != 0 {
		t.Fatalf("after the sync: %d messages, forks %v %v", n, m.Forks, m.ChainForks)
	}
	if got := wantSeq(l.Want(cb), a.id()); got != talk {
		t.Fatalf("version vector %d, want %d", got, talk)
	}
}

func wantSeq(m *convlog.Sync, author types.PeerID) uint64 {
	for _, h := range m.GetWant().GetHave() {
		if bytes.Equal(h.GetAuthor(), author[:]) {
			return h.GetSeq()
		}
	}
	return 0
}

// One event of the middle of a chat is damaged: the others show at once and the peer hands that one over again.
func TestCorruptEventComesBack(t *testing.T) {
	s, src, a, b, _ := twoSides(t)
	s.damage(eventNo(250))
	src = logOn(s.st.Store("writer"), s.ids, a)
	l := logOn(s.kv(), s.ids, b)
	cb := convlog.DM(b.id(), a.id())
	if n := shown(t, l, cb); n != talk-1 {
		t.Fatalf("%d messages shown, want %d", n, talk-1)
	}
	resync(t, l, src, a, b)
}

// A damaged counter record or derived record is computed again from the events.
func TestCorruptDerivedRecords(t *testing.T) {
	for _, prefix := range []string{"cl/v/", "cl/s/", "cl/o/", "cl/i/", "cl/l/", "cl/b/"} {
		t.Run(prefix[3:4], func(t *testing.T) {
			s, src, a, b, _ := twoSides(t)
			// the reader's namespace only: the writer keeps its records
			s.damage(func(k []byte) bool { return bytes.Contains(k, []byte("v2/app/convs")) && under(prefix)(k) })
			src = logOn(s.st.Store("writer"), s.ids, a)
			l := logOn(s.kv(), s.ids, b)
			cb := convlog.DM(b.id(), a.id())
			if n := shown(t, l, cb); n != talk {
				t.Fatalf("%d messages shown, want %d", n, talk)
			}
			resync(t, l, src, a, b)
		})
	}
}

// An event that reads but does not verify is set aside when it is to be handed on, and asked for again.
func TestCorruptSignature(t *testing.T) {
	s, src, a, b, raws := twoSides(t)
	var e convlog.Event
	if err := proto.Unmarshal(raws[249], &e); err != nil {
		t.Fatal(err)
	}
	e.Sig[0] ^= 1
	bad, err := proto.Marshal(&e)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := s.kv().Scan([]byte("cl/e/"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.kv().Put(entries[249].Key, bad); err != nil {
		t.Fatal(err)
	}
	l := logOn(s.kv(), s.ids, b)
	cb := convlog.DM(b.id(), a.id())
	// the writer has lost the chat and asks for all of it
	fresh := logOn(s.st.Store("writer-again"), s.ids, a)
	c := convlog.DM(a.id(), b.id())
	if err := fresh.Open(c); err != nil {
		t.Fatal(err)
	}
	exchange(fresh, l, a.id(), b.id(), []*convlog.Sync{fresh.Want(c)})
	if got := wantSeq(l.Want(cb), a.id()); got != 249 {
		t.Fatalf("version vector %d, want 249", got)
	}
	resync(t, l, src, a, b)
}

// A rebuild that meets an event that does not verify sets it aside too: the copy a peer hands over is not a second
// event under its number.
func TestCorruptSignatureMetByRebuild(t *testing.T) {
	s, src, a, b, raws := twoSides(t)
	var e convlog.Event
	if err := proto.Unmarshal(raws[249], &e); err != nil {
		t.Fatal(err)
	}
	e.Sig[0] ^= 1
	bad, err := proto.Marshal(&e)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := s.kv().Scan([]byte("cl/e/"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.kv().Put(entries[249].Key, bad); err != nil {
		t.Fatal(err)
	}
	// a damaged view makes the conversation be computed again
	s.damage(func(k []byte) bool { return bytes.Contains(k, []byte("v2/app/convs")) && under("cl/s/")(k) })
	src = logOn(s.st.Store("writer"), s.ids, a)
	l := logOn(s.kv(), s.ids, b)
	if n := shown(t, l, convlog.DM(b.id(), a.id())); n != talk-1 {
		t.Fatalf("%d messages shown, want %d", n, talk-1)
	}
	resync(t, l, src, a, b)
}

// With its counter record damaged the chat is still in the list after a restart, with its last message, before
// anything asks for it by name. That also holds where only this side has written.
func TestCorruptCountersKeepTheChatListed(t *testing.T) {
	s, _, a, b, _ := twoSides(t)
	own := logOn(s.st.Store("own"), s.ids, a)
	if _, _, err := own.AppendMessage(convlog.DM(a.id(), b.id()), "alone", 0, "", convlog.EventID{}, convlog.EventID{}); err != nil {
		t.Fatal(err)
	}
	for _, ns := range []string{"v2/app/convs", "own"} {
		s.damage(func(k []byte) bool { return bytes.Contains(k, []byte(ns)) && under("cl/v/")(k) })
	}
	for _, x := range []struct {
		ns   string
		w    who
		peer types.PeerID
		seq  uint64
	}{{"v2/app/convs", b, a.id(), talk}, {"own", a, b.id(), 1}} {
		list, err := logOn(s.st.Store(x.ns), s.ids, x.w).Conversations()
		if err != nil || len(list) != 1 {
			t.Fatalf("%s: %d chats listed (%v)", x.ns, len(list), err)
		}
		if m := list[0]; m.LastID == "" || m.VV[a.id().String()] != x.seq || m.Peer != x.peer.String() {
			t.Fatalf("%s: %+v", x.ns, m)
		}
	}
}

// After a clean stop nothing is looked over: the records are read when they are used. One that does not read sets
// the check off then.
func TestCorruptCleanStartChecksNothing(t *testing.T) {
	s, src, a, b, _ := twoSides(t)
	s.cut(eventNo(250))
	src = logOn(s.st.Store("writer"), s.ids, a)
	l := logOn(s.kv(), s.ids, b)
	cb := convlog.DM(b.id(), a.id())
	if n := shown(t, l, cb); n != talk {
		t.Fatalf("a clean start looked over the events: %d messages shown", n)
	}
	// the writer lost the chat and asks for all of it: the events are read, and the bad one is met
	fresh := logOn(s.st.Store("writer-again"), s.ids, a)
	c := convlog.DM(a.id(), b.id())
	if err := fresh.Open(c); err != nil {
		t.Fatal(err)
	}
	exchange(fresh, l, a.id(), b.id(), []*convlog.Sync{fresh.Want(c)})
	resync(t, l, src, a, b)
	if entries, err := s.kv().Scan([]byte("cl/e/"), 1000); err != nil || len(entries) != talk {
		t.Fatalf("%d events kept (%v)", len(entries), err)
	}
}

// A damaged record of the history met after a clean start is put right at once.
func TestCorruptCleanStartDamagedHistory(t *testing.T) {
	s, _, a, b, _ := twoSides(t)
	s.cut(func(k []byte) bool { return bytes.Contains(k, []byte("v2/app/convs")) && under("cl/s/")(k) })
	if n := shown(t, logOn(s.kv(), s.ids, b), convlog.DM(b.id(), a.id())); n != talk {
		t.Fatalf("%d messages shown, want %d", n, talk)
	}
}

// Where the record that names the conversation is gone too, its events name a direct chat.
func TestCorruptCountersAndNameFromEvents(t *testing.T) {
	s, _, a, b, _ := twoSides(t)
	for _, p := range []string{"cl/w/", "cl/v/"} {
		s.damage(func(k []byte) bool { return bytes.Contains(k, []byte("v2/app/convs")) && under(p)(k) })
	}
	list, err := logOn(s.kv(), s.ids, b).Conversations()
	if err != nil || len(list) != 1 || list[0].Peer != a.id().String() || list[0].LastID == "" {
		t.Fatalf("%+v (%v)", list, err)
	}
}

// A group that cannot be computed again yet (nobody to weigh its events by) is listed as being restored.
func TestCorruptCountersListedAsRestoring(t *testing.T) {
	a := newWho(t)
	s := newSpoilt(t)
	g := convlog.Group("restoring")
	if err := logOn(s.kv(), s.ids, a).Open(g); err != nil {
		t.Fatal(err)
	}
	s.damage(under("cl/v/"))
	list, err := logOn(s.kv(), s.ids, a).Conversations()
	if err != nil || len(list) != 1 || list[0].Group != "restoring" || !list[0].Restoring {
		t.Fatalf("%+v (%v)", list, err)
	}
}
