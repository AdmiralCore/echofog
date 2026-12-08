package mailbox

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/store"
)

// badRecordKV is a store in which one record cannot be read: err says whether the value does not
// open (store.ErrValueDamaged: scans can pass over it) or the disk failed.
type badRecordKV struct {
	store.KV
	bad []byte
	err error
	// getOnly leaves the scans whole: the record fails when it is read by its key
	getOnly bool
}

func (b *badRecordKV) Get(k []byte) ([]byte, error) {
	if bytes.Equal(k, b.bad) {
		return nil, b.err
	}
	return b.KV.Get(k)
}

func (b *badRecordKV) Salvage(prefix, start []byte, limit int) ([]store.Entry, [][]byte, error) {
	all, err := b.KV.ScanFrom(prefix, start, limit)
	var entries []store.Entry
	var damaged [][]byte
	for _, e := range all {
		switch {
		case b.getOnly || !bytes.Equal(e.Key, b.bad):
			entries = append(entries, e)
		case errors.Is(b.err, store.ErrValueDamaged):
			damaged = append(damaged, e.Key)
		default:
			return nil, nil, b.err
		}
	}
	return entries, damaged, err
}

func (b *badRecordKV) ScanFrom(prefix, start []byte, limit int) ([]store.Entry, error) {
	entries, damaged, err := b.Salvage(prefix, start, limit)
	if err == nil && len(damaged) > 0 {
		err = b.err
	}
	return entries, err
}

func (b *badRecordKV) Scan(prefix []byte, limit int) ([]store.Entry, error) {
	return b.ScanFrom(prefix, nil, limit)
}

// twoQueues is queue f.queue with two letters beside another queue of the same owner.
type twoQueues struct {
	*fixture
	kv    *badRecordKV
	log   *bytes.Buffer
	other []byte
	ids   [][]byte // the letters of f.queue
	index [][]byte // and their index entries
}

func newTwoQueues(t *testing.T, ttlDays uint32) *twoQueues {
	t.Helper()
	w := &twoQueues{log: &bytes.Buffer{}, other: bytes.Repeat([]byte{0x91}, QueueSize)}
	w.fixture = newFixture(t, func(c *Config) { c.Log = slog.New(slog.NewTextHandler(w.log, nil)) })
	w.create(t, w.peer(1), ttlDays, false, 0)
	if _, err := w.srv.CreateQueue(w.peer(1), QueueCreate{Req: 1, Queue: w.other, AuthKey: w.authKey()}); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"first", "second"} {
		_, id := w.deposit(t, w.peer(1), []byte(text), 0)
		w.ids = append(w.ids, id)
		w.index = append(w.index, expiryKey(w.queue, id, w.srv.itemExpiry(w.clock.Now().UnixNano()), false))
	}
	w.kv = &badRecordKV{KV: w.fixture.kv}
	w.srv.cfg.Store = w.kv
	return w
}

// otherWorks puts a letter into the other queue and reads that queue.
func (w *twoQueues) otherWorks(t *testing.T) {
	t.Helper()
	p := w.peer(1)
	status, _, err := w.srv.Deposit(p, Deposit{Queue: w.other, Blob: []byte("elsewhere")})
	if err != nil || status != StatusStored {
		t.Fatalf("deposit into another queue: status %d, err %v", status, err)
	}
	items, _, err := w.srv.Fetch(context.Background(), p, Fetch{Req: 2, Queue: w.other, Max: 10,
		Auth: signFor(t, w.signer, OpFetch, p.SID, w.other, 2)})
	if err != nil || len(items) == 0 {
		t.Fatalf("fetch from another queue: %d letters, err %v", len(items), err)
	}
}

func (w *twoQueues) assertTotals(t *testing.T, want uint64) {
	t.Helper()
	w.srv.mu.Lock()
	defer w.srv.mu.Unlock()
	total, err := w.srv.totalLocked(false)
	if err != nil || total.Items != want {
		t.Fatalf("totals %d (%v), want %d", total.Items, err, want)
	}
}

func (w *twoQueues) assertLogged(t *testing.T, what string) {
	t.Helper()
	if !strings.Contains(w.log.String(), what) {
		t.Fatalf("log lacks %q: %q", what, w.log.String())
	}
}

// the two ways a record is damaged: its value does not open, or it opens and makes no sense
var harms = map[string]func(t *testing.T, w *twoQueues, key []byte){
	"does not open": func(_ *testing.T, w *twoQueues, key []byte) { w.kv.bad, w.kv.err = key, store.ErrValueDamaged },
	"cut short":     func(t *testing.T, w *twoQueues, key []byte) { mustPut(t, w.fixture.kv, key, []byte{1, 2}) },
}

// A damaged letter is dropped and counted out; the rest of its queue is read.
func TestADamagedLetterIsDroppedFromAFetch(t *testing.T) {
	for name, harm := range harms {
		t.Run(name, func(t *testing.T) {
			w := newTwoQueues(t, 0)
			harm(t, w, itemKey(w.queue, w.ids[0]))
			items, _ := w.fetch(t, w.peer(1), nil, 10, 0)
			if len(items) != 1 || string(items[0].Blob) != "second" {
				t.Fatalf("fetched %d letters", len(items))
			}
			w.assertTotals(t, 1)
			w.assertLogged(t, "damaged letter")
			w.otherWorks(t)
		})
	}
}

func TestADamagedLetterIsDroppedByAnAck(t *testing.T) {
	for name, harm := range harms {
		t.Run(name, func(t *testing.T) {
			w := newTwoQueues(t, 0)
			harm(t, w, itemKey(w.queue, w.ids[0]))
			if err := w.ackIDs(t, w.ids); err != nil {
				t.Fatal(err)
			}
			w.assertTotals(t, 0)
		})
	}
}

// A damaged letter in a queue that runs out does not stop the others.
func TestADamagedLetterOfAnExpiredQueueDoesNotStopTheOthers(t *testing.T) {
	for name, harm := range harms {
		t.Run(name, func(t *testing.T) {
			w := newTwoQueues(t, 1)
			harm(t, w, itemKey(w.queue, w.ids[0]))
			w.clock.Advance(25 * time.Hour)
			w.otherWorks(t)
			w.assertTotals(t, 1)
			w.assertLogged(t, "damaged letter")
		})
	}
}

// A damaged entry of the expiry index is dropped and its letter counted out.
func TestADamagedIndexEntryDoesNotStopTheOthers(t *testing.T) {
	for name, harm := range harms {
		t.Run(name, func(t *testing.T) {
			w := newTwoQueues(t, 0)
			harm(t, w, w.index[0])
			w.clock.Advance(w.srv.lim.ItemTTL + time.Second)
			w.otherWorks(t)
			w.assertTotals(t, 1)
			w.assertLogged(t, "damaged expiry index entry")
		})
	}
	t.Run("key that names nothing", func(t *testing.T) {
		w := newTwoQueues(t, 0)
		mustPut(t, w.fixture.kv, []byte(expiryIndexPrefix+"\x00short"), expiryIndexValue(1))
		w.otherWorks(t)
		w.assertLogged(t, "damaged expiry index entry")
	})
}

// A read that fails drops nothing: its queue waits, the others work, and a later pass finishes.
func TestAFailedReadOfAnExpiredQueueIsTriedAgain(t *testing.T) {
	for name, c := range map[string]struct {
		ttlDays uint32
		after   time.Duration
		key     func(w *twoQueues) []byte
	}{
		"record of an expired queue":  {1, 25 * time.Hour, func(w *twoQueues) []byte { return queueKey(w.queue) }},
		"letter of an expired queue":  {1, 25 * time.Hour, func(w *twoQueues) []byte { return itemKey(w.queue, w.ids[0]) }},
		"record of an expired letter": {0, 7*24*time.Hour + time.Second, func(w *twoQueues) []byte { return queueKey(w.queue) }},
	} {
		t.Run(name, func(t *testing.T) {
			w := newTwoQueues(t, c.ttlDays)
			w.kv.bad, w.kv.err = c.key(w), errDisk
			w.clock.Advance(c.after)
			w.otherWorks(t)
			w.otherWorks(t)
			w.assertLogged(t, "read failed")
			w.assertTotals(t, 4) // nothing is counted out while the read fails
			w.kv.bad = nil
			w.clock.Advance(w.srv.lim.ItemTTL - c.after + time.Second)
			if err := w.prune(); err != nil {
				t.Fatal(err)
			}
			w.assertTotals(t, 2) // the two letters of the other queue
		})
	}
}

// An index entry that cannot be read is not damage: its letter and the entry stay.
func TestAnIndexEntryThatCannotBeReadKeepsItsLetter(t *testing.T) {
	w := newTwoQueues(t, 0)
	w.kv.bad, w.kv.err, w.kv.getOnly = w.index[0], errDisk, true
	w.clock.Advance(w.srv.lim.ItemTTL + time.Second)
	w.otherWorks(t)
	w.assertLogged(t, "read failed")
	w.assertTotals(t, 2) // the letter that waits and the one just deposited
	for _, key := range [][]byte{w.index[0], itemKey(w.queue, w.ids[0])} {
		if _, err := w.fixture.kv.Get(key); err != nil {
			t.Fatalf("a record was dropped on a failed read: %v", err)
		}
	}
}

// fetchBoth is one FETCH_MANY of the two queues.
func (w *twoQueues) fetchBoth(t *testing.T) (Items, error) {
	t.Helper()
	p := w.peer(1)
	m := FetchManyFrame{Req: 5, Max: 10}
	for _, q := range [][]byte{w.queue, w.other} {
		m.Queues = append(m.Queues, QueueProof{Queue: q, Auth: signFor(t, w.signer, OpFetch, p.SID, q, 5)})
	}
	return w.srv.FetchMany(context.Background(), p, m)
}

// A queue that cannot be read does not take the other queues of one request with it, whether its
// record fails or its letters do.
func TestFetchManyPassesOverAQueueThatCannotBeRead(t *testing.T) {
	for name, key := range map[string]func(w *twoQueues) []byte{
		"record":  func(w *twoQueues) []byte { return queueKey(w.queue) },
		"letters": func(w *twoQueues) []byte { return itemKey(w.queue, w.ids[0]) },
	} {
		t.Run(name, func(t *testing.T) {
			w := newTwoQueues(t, 0)
			w.otherWorks(t)
			w.kv.bad, w.kv.err = key(w), errDisk
			got, err := w.fetchBoth(t)
			if err != nil || len(got.Items) != 1 || len(got.Unknown) != 0 {
				t.Fatalf("%d letters, %d queues unknown, err %v", len(got.Items), len(got.Unknown), err)
			}
		})
	}
}

// A queue record that does not open is lost for good, as one that does not parse: the queue is
// named unknown, and does not turn every request that names it into an error.
func TestFetchManyNamesADamagedQueueUnknown(t *testing.T) {
	w := newTwoQueues(t, 0)
	w.kv.bad, w.kv.err = queueKey(w.queue), store.ErrValueDamaged
	got, err := w.fetchBoth(t)
	if err != nil || len(got.Unknown) != 1 || !bytes.Equal(got.Unknown[0], w.queue) {
		t.Fatalf("unknown %x, err %v", got.Unknown, err)
	}
}

// A queue record that does not open does not stop the mailbox from starting.
func TestARecordThatDoesNotOpenDoesNotStopTheStart(t *testing.T) {
	w := newTwoQueues(t, 0)
	cfg := w.cfg
	cfg.Store = &badRecordKV{KV: w.fixture.kv, bad: queueKey(w.queue), err: store.ErrValueDamaged}
	if _, err := New(cfg); err != nil {
		t.Fatal(err)
	}
}
