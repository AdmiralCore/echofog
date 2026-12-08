package mailbox

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// twoLetters is a private queue with two letters on a server whose store and log the test holds.
func twoLetters(t *testing.T, ttlDays uint32) (*fixture, *faultKV, *bytes.Buffer, [][]byte) {
	t.Helper()
	log := &bytes.Buffer{}
	f := newFixture(t, func(c *Config) { c.Log = slog.New(slog.NewTextHandler(log, nil)) })
	f.create(t, f.peer(1), ttlDays, false, 0)
	var ids [][]byte
	for _, text := range []string{"first", "second"} {
		_, id := f.deposit(t, f.peer(1), []byte(text), 0)
		ids = append(ids, id)
	}
	kv := &faultKV{KV: f.kv, fail: func(string, []byte) bool { return false }}
	f.srv.cfg.Store = kv
	return f, kv, log, ids
}

func (f *fixture) ackIDs(t *testing.T, ids [][]byte) error {
	t.Helper()
	p := f.peer(1)
	return f.srv.Ack(p, Ack{Req: 3, Queue: f.queue, IDs: ids, Auth: signFor(t, f.signer, OpAck, p.SID, f.queue, 3)})
}

func (f *fixture) prune() error {
	f.srv.mu.Lock()
	defer f.srv.mu.Unlock()
	return f.srv.pruneExpiredLocked(f.clock.Now())
}

// counted is the letters the relay totals and the queue record name.
func (f *fixture) counted(t *testing.T) (total, queue uint64) {
	t.Helper()
	f.srv.mu.Lock()
	defer f.srv.mu.Unlock()
	c, err := f.srv.totalLocked(false)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := f.kv.Get(queueKey(f.queue))
	if err != nil {
		return c.Items, 0
	}
	rec, err := f.srv.queueFrom(raw)
	if err != nil {
		t.Fatal(err)
	}
	return c.Items, uint64(rec.Count)
}

func isTotals(op string, k []byte) bool      { return op == "put" && bytes.Equal(k, totalsKey(false)) }
func isQueueRecord(op string, k []byte) bool { return op == "put" && bytes.HasPrefix(k, []byte("q/")) }

// Letters that are removed while a counter cannot be written are counted out later.
func TestARemovalThatIsNotCountedIsCountedLater(t *testing.T) {
	paths := map[string]struct {
		ttlDays uint32
		remove  func(t *testing.T, f *fixture, ids [][]byte) error
	}{
		"ack": {remove: func(t *testing.T, f *fixture, ids [][]byte) error { return f.ackIDs(t, ids) }},
		"item expiry": {remove: func(_ *testing.T, f *fixture, _ [][]byte) error {
			f.clock.Advance(f.srv.lim.ItemTTL + time.Second)
			return f.prune()
		}},
		"queue expiry": {ttlDays: 1, remove: func(_ *testing.T, f *fixture, _ [][]byte) error {
			f.clock.Advance(24*time.Hour + time.Second)
			return f.prune()
		}},
		"expired page": {remove: func(_ *testing.T, f *fixture, _ [][]byte) error {
			f.clock.Advance(f.srv.lim.ItemTTL + time.Second)
			f.srv.mu.Lock()
			defer f.srv.mu.Unlock()
			raw, err := f.kv.Get(queueKey(f.queue))
			if err != nil {
				return err
			}
			rec, err := f.srv.queueFrom(raw)
			if err != nil {
				return err
			}
			_, _, err = f.srv.itemsLocked(f.queue, rec, nil, 10, f.clock.Now())
			return err
		}},
	}
	faults := map[string]func(string, []byte) bool{"totals": isTotals, "queue record": isQueueRecord}
	for path, c := range paths {
		for name, fault := range faults {
			if path == "queue expiry" && name == "queue record" {
				continue // the record leaves with the queue: it is not rewritten
			}
			t.Run(path+"/"+name, func(t *testing.T) {
				f, kv, log, ids := twoLetters(t, c.ttlDays)
				kv.fail = fault
				if err := c.remove(t, f, ids); !errors.Is(err, errDisk) {
					t.Fatalf("err %v", err)
				}
				if !strings.Contains(log.String(), "not counted out") {
					t.Fatalf("log: %q", log.String())
				}
				kv.fail = func(string, []byte) bool { return false }
				f.clock.Advance(f.srv.lim.ItemTTL + time.Second)
				if err := f.prune(); err != nil {
					t.Fatal(err)
				}
				if total, queue := f.counted(t); total != 0 || queue != 0 {
					t.Fatalf("totals %d, queue %d with no letter left", total, queue)
				}
			})
		}
	}
}

// A removal that stops half way counts out what it removed.
func TestAHalfDoneAckCountsWhatItRemoved(t *testing.T) {
	f, kv, _, ids := twoLetters(t, 0)
	kv.fail = func(op string, k []byte) bool {
		return op == "delete" && bytes.Equal(k, itemKey(f.queue, ids[1]))
	}
	if err := f.ackIDs(t, ids); !errors.Is(err, errDisk) {
		t.Fatalf("err %v", err)
	}
	if total, queue := f.counted(t); total != 1 || queue != 1 {
		t.Fatalf("totals %d, queue %d with one letter left", total, queue)
	}
}

// A letter whose index entry cannot be deleted stays counted until the index takes it out, once.
func TestAnIndexEntryThatStaysIsCountedOnce(t *testing.T) {
	f, kv, _, _ := twoLetters(t, 1)
	kv.fail = func(op string, k []byte) bool {
		if op != "delete" || !bytes.HasPrefix(k, []byte(expiryIndexPrefix)) {
			return false
		}
		_, _, isQueue, _, _, err := parseExpiryKey(k)
		return err == nil && !isQueue
	}
	f.clock.Advance(24*time.Hour + time.Second)
	if err := f.prune(); err != nil {
		t.Fatal(err)
	}
	kv.fail = func(string, []byte) bool { return false }
	f.clock.Advance(f.srv.lim.ItemTTL)
	if err := f.prune(); err != nil {
		t.Fatal(err)
	}
	if total, _ := f.counted(t); total != 0 || f.srv.UnderflowErrors() != 0 {
		t.Fatalf("totals %d, underflows %d", total, f.srv.UnderflowErrors())
	}
}
