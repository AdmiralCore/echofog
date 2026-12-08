package mailbox

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/store"
)

// One queue whose record is damaged does not stop the mailbox for everybody else.
func TestADamagedQueueDoesNotStopTheOthers(t *testing.T) {
	damage := map[string]func(f *fixture){
		"cut short": func(f *fixture) { mustPut(t, f.kv, queueKey(f.queue), []byte{queueRecordVersion, 1}) },
		"no key": func(f *fixture) { // parses, and cannot be written back: it has no key to seal
			raw, err := f.kv.Get(queueKey(f.queue))
			if err != nil {
				t.Fatal(err)
			}
			clear(raw[35 : 35+authKeySealedSize])
			mustPut(t, f.kv, queueKey(f.queue), raw)
		},
	}
	// what runs out first: the letter, or the queue that holds it
	ends := map[string]struct {
		ttlDays uint32
		after   time.Duration
	}{
		"letter": {after: 7*24*time.Hour + time.Second},
		"queue":  {ttlDays: 1, after: 24*time.Hour + time.Second},
	}
	for name, harm := range damage {
		for end, c := range ends {
			t.Run(name+"/"+end, func(t *testing.T) {
				log := &bytes.Buffer{}
				f := newFixture(t, func(cfg *Config) { cfg.Log = slog.New(slog.NewTextHandler(log, nil)) })
				f.create(t, f.peer(1), c.ttlDays, false, 0)
				f.deposit(t, f.peer(1), []byte("in the damaged queue"), 0)
				other := bytes.Repeat([]byte{0x91}, QueueSize)
				if _, err := f.srv.CreateQueue(f.peer(1), QueueCreate{Req: 1, Queue: other, AuthKey: f.authKey()}); err != nil {
					t.Fatal(err)
				}
				harm(f)
				f.clock.Advance(c.after)
				for i := range 3 {
					status, _, err := f.srv.Deposit(f.peer(1), Deposit{Queue: other, Blob: []byte{byte(i)}})
					if err != nil || status != StatusStored {
						t.Fatalf("deposit %d into another queue: status %d, err %v", i, status, err)
					}
				}
				// a queue that expires is not written back, so one without a key leaves as any other
				if !(name == "no key" && end == "queue") && !strings.Contains(log.String(), "queue record") {
					t.Fatalf("log: %q", log.String())
				}
				// a queue that ran out before its letter leaves it to the letter's own term
				f.clock.Advance(7*24*time.Hour - c.after + time.Second)
				if err := f.prune(); err != nil {
					t.Fatal(err)
				}
				f.srv.mu.Lock()
				defer f.srv.mu.Unlock()
				if total, err := f.srv.totalLocked(false); err != nil || total.Items != 3 {
					t.Fatalf("totals %d (%v), want the 3 letters of the other queue", total.Items, err)
				}
			})
		}
	}
}

func mustPut(t *testing.T, kv store.KV, key, value []byte) {
	t.Helper()
	if err := kv.Put(key, value); err != nil {
		t.Fatal(err)
	}
}
