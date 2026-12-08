package mailbox

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/store"
)

var errDisk = errors.New("the disk refused the write")

// faultKV refuses the writes fail names; op is "put" or "delete".
type faultKV struct {
	store.KV
	fail func(op string, key []byte) bool
}

func (f *faultKV) Put(k, v []byte) error {
	if f.fail("put", k) {
		return errDisk
	}
	return f.KV.Put(k, v)
}

func (f *faultKV) PutTTL(k, v []byte, ttl time.Duration) error {
	if f.fail("put", k) {
		return errDisk
	}
	return f.KV.PutTTL(k, v, ttl)
}

func (f *faultKV) Delete(k []byte) error {
	if f.fail("delete", k) {
		return errDisk
	}
	return f.KV.Delete(k)
}

// faulted is a public queue on a server whose store and log the test holds.
func faulted(t *testing.T) (*fixture, *faultKV, *bytes.Buffer, Deposit) {
	t.Helper()
	log := &bytes.Buffer{}
	f := newFixture(t, func(c *Config) { c.Log = slog.New(slog.NewTextHandler(log, nil)) })
	f.create(t, f.peer(1), 0, true, 8) // the default lifetime
	m := Deposit{Queue: f.queue, Blob: []byte("a letter")}
	for !ValidPow(m.Queue, m.Blob, m.Pow, 8) || m.Pow == 0 {
		m.Pow++
	}
	kv := &faultKV{KV: f.kv, fail: func(string, []byte) bool { return false }}
	f.srv.cfg.Store = kv
	return f, kv, log, m
}

func assertNothingCounted(t *testing.T, f *fixture) {
	t.Helper()
	f.srv.mu.Lock()
	defer f.srv.mu.Unlock()
	rec, err := f.srv.loadQueueLocked(f.queue, f.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	total, err := f.srv.totalLocked(true)
	if err != nil {
		t.Fatal(err)
	}
	dedupe, err := f.srv.dedupeCountLocked()
	if err != nil {
		t.Fatal(err)
	}
	if rec.Count != 0 || rec.Bytes != 0 || total.Items != 0 || total.Bytes != 0 || dedupe != 0 {
		t.Fatalf("queue %d/%d, totals %d/%d, dedupe %d after a refused deposit",
			rec.Count, rec.Bytes, total.Items, total.Bytes, dedupe)
	}
}

// Whichever write of a deposit fails, what was already counted is taken back, and the memory of
// duplicates with it: the same letter sent again is stored, not just answered as stored.
func TestAFailedDepositWriteLeavesNothingCounted(t *testing.T) {
	for _, prefix := range []string{"q/", string(totalsKey(true)), "p/", "pd/", "u/"} {
		t.Run(prefix, func(t *testing.T) {
			f, kv, _, m := faulted(t)
			left := 1
			kv.fail = func(op string, k []byte) bool {
				if op != "put" || !bytes.HasPrefix(k, []byte(prefix)) || left == 0 {
					return false
				}
				left--
				return true
			}
			if _, _, err := f.srv.Deposit(f.peer(1), m); !errors.Is(err, errDisk) {
				t.Fatalf("err %v", err)
			}
			if left != 0 {
				t.Fatal("no write of this kind: the case tests nothing")
			}
			assertNothingCounted(t, f)
			status, id, err := f.srv.Deposit(f.peer(1), m)
			if err != nil || status != StatusStored || len(id) == 0 {
				t.Fatalf("sent again: status %d, id %x, err %v", status, id, err)
			}
		})
	}
}

// A counter that cannot be put back is named in the error and in the log.
func TestACounterThatCannotBeTakenBackIsReported(t *testing.T) {
	f, kv, log, m := faulted(t)
	queueWrites := 0
	kv.fail = func(op string, k []byte) bool {
		if op == "put" && bytes.HasPrefix(k, []byte("q/")) {
			queueWrites++
			return queueWrites > 1 // the count goes up, then cannot come down
		}
		return op == "put" && bytes.Equal(k, totalsKey(true))
	}
	_, _, err := f.srv.Deposit(f.peer(1), m)
	if !errors.Is(err, errDisk) || !strings.Contains(err.Error(), "undo queue counter") {
		t.Fatalf("err %v", err)
	}
	if !strings.Contains(log.String(), "quota counters may be off") {
		t.Fatalf("log: %q", log.String())
	}
}

// A blob that cannot be deleted after a refused deposit is said, not forgotten.
func TestAFailedDeleteIsLogged(t *testing.T) {
	f, kv, log, m := faulted(t)
	kv.fail = func(op string, k []byte) bool {
		return op == "delete" || bytes.Equal(k, totalsKey(true))
	}
	if _, _, err := f.srv.Deposit(f.peer(1), m); !errors.Is(err, errDisk) {
		t.Fatalf("err %v", err)
	}
	if !strings.Contains(log.String(), "an uncounted blob stays") {
		t.Fatalf("log: %q", log.String())
	}
}
