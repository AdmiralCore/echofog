package mailbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/store"
)

// slowItems is a store in which writing the item of some queues takes long; held, when it is set,
// is what such a write waits for instead.
type slowItems struct {
	store.KV
	queues [][]byte
	delay  time.Duration
	held   chan struct{}
	begun  chan struct{}
}

func (s slowItems) PutTTL(key, value []byte, ttl time.Duration) error {
	for _, q := range s.queues {
		if bytes.HasPrefix(key, itemPrefix(q)) {
			if s.held != nil {
				err := s.KV.PutTTL(key, value, ttl) // the blob is in the store, its writer not done
				s.begun <- struct{}{}
				<-s.held
				return err
			}
			time.Sleep(s.delay)
		}
	}
	return s.KV.PutTTL(key, value, ttl)
}

// forwardedAtOnce hands M 200 deposits of 20 queues at once, as two forwarding relays do, and
// returns how long the answers took, shortest first: for the first slow queues and for the others.
func forwardedAtOnce(t *testing.T, slow int, delay time.Duration) (slowTook, fastTook []time.Duration) {
	t.Helper()
	const queues, each = 20, 10
	ids := make([][]byte, queues)
	for i := range ids {
		ids[i] = bytes.Repeat([]byte{byte(i + 1)}, QueueSize)
	}
	f := newFixture(t, func(c *Config) {
		l := AnchorLimits()
		c.Limits = &l
		c.Now = time.Now
		if slow > 0 {
			c.Store = slowItems{KV: c.Store, queues: ids[:slow], delay: delay}
		}
	})
	for i, q := range ids {
		if _, err := f.srv.CreateQueue(f.peer(1), QueueCreate{Req: uint64(i + 1), Queue: q, AuthKey: f.authKey()}); err != nil {
			t.Fatalf("queue %d: %v", i, err)
		}
	}
	sealed := make([][]byte, queues*each)
	for i := range sealed {
		eph := make([]byte, 32)
		if _, err := io.ReadFull(rand.Reader, eph); err != nil {
			t.Fatal(err)
		}
		dep := Deposit{Req: 1, Queue: ids[i%queues], Blob: binary.BigEndian.AppendUint64(make([]byte, 1000), uint64(i))}
		s, err := SealForward(eph, f.hs.Public().Key(), dep.Append(nil))
		if err != nil {
			t.Fatal(err)
		}
		sealed[i] = s
	}
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		start = make(chan struct{})
	)
	for i := range sealed {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			began := time.Now()
			st, err := f.srv.Forward(context.Background(), f.otherPeer(byte(1+i%2)), Forward{Req: 1, Relay: f.self[:], Sealed: sealed[i]})
			took := time.Since(began)
			if err != nil || st != StatusStored {
				t.Errorf("deposit %d: status %d, %v", i, st, err)
			}
			mu.Lock()
			defer mu.Unlock()
			if i%queues < slow {
				slowTook = append(slowTook, took)
			} else {
				fastTook = append(fastTook, took)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	slices.Sort(slowTook)
	slices.Sort(fastTook)
	return slowTook, fastTook
}

// An anchor that gets two hundred forwarded deposits at once from two relays answers each of them
// within the time a forwarding relay waits for it.
func TestTwoHundredForwardedDepositsAreAnsweredInTime(t *testing.T) {
	_, took := forwardedAtOnce(t, 0, 0)
	t.Logf("200 forwarded deposits: median %v, longest %v", took[len(took)/2], took[len(took)-1])
	if last := took[len(took)-1]; last >= ForwardWait {
		t.Fatalf("the longest answer took %v, a forwarding relay waits %v", last, ForwardWait)
	}
}

// The writes of five of the queues are slow: the deposits of the other fifteen are not held up.
func TestSlowQueuesDoNotHoldTheOthers(t *testing.T) {
	slow, fast := forwardedAtOnce(t, 5, 400*time.Millisecond)
	t.Logf("slow queues: longest %v; the others: median %v, longest %v", slow[len(slow)-1], fast[len(fast)/2], fast[len(fast)-1])
	if last := fast[len(fast)-1]; last >= time.Second {
		t.Fatalf("a deposit to a queue that is not slow waited %v", last)
	}
}

// While the item of a deposit is being written, its queue does not give it out and counts nothing
// of it; once it is stored it does.
func TestAnItemBeingWrittenIsNotGivenOut(t *testing.T) {
	q := bytes.Repeat([]byte{0x90}, QueueSize)
	held, begun := make(chan struct{}), make(chan struct{}, 1)
	f := newFixture(t, func(c *Config) { c.Store = slowItems{KV: c.Store, queues: [][]byte{q}, held: held, begun: begun} })
	owner := f.peer(1)
	f.create(t, owner, 0, false, 0)
	done := make(chan uint32, 1)
	go func() {
		st, _, err := f.srv.Deposit(f.otherPeer(2), Deposit{Req: 1, Queue: q, Blob: []byte("letter")})
		if err != nil {
			t.Errorf("deposit: %v", err)
		}
		done <- st
	}()
	<-begun
	given := make(chan int, 1)
	go func() {
		f.srv.mu.Lock()
		defer f.srv.mu.Unlock()
		rec, err := f.srv.loadQueueLocked(q, f.clock.Now())
		if err != nil {
			t.Errorf("queue: %v", err)
		}
		items, _, err := f.srv.itemsLocked(q, rec, nil, 10, f.clock.Now())
		if err != nil {
			t.Errorf("items: %v", err)
		}
		given <- len(items) + int(rec.Count)
	}()
	select {
	case n := <-given:
		if n != 0 {
			t.Errorf("an item being written is given out or counted: %d", n)
		}
	case <-time.After(5 * time.Second):
		t.Error("the queue cannot be read while an item is being written")
	}
	close(held)
	if st := <-done; st != StatusStored {
		t.Fatalf("status %d", st)
	}
	f.srv.mu.Lock()
	defer f.srv.mu.Unlock()
	rec, err := f.srv.loadQueueLocked(q, f.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	if items, _, err := f.srv.itemsLocked(q, rec, nil, 10, f.clock.Now()); err != nil || len(items) != 1 || rec.Count != 1 {
		t.Fatalf("after the write: %d items, count %d, %v", len(items), rec.Count, err)
	}
}

// Deposits that are written at once do not pass the limit of their queue, and what is refused
// leaves nothing in the store.
func TestDepositsAtOnceKeepTheLimitOfTheirQueue(t *testing.T) {
	q := bytes.Repeat([]byte{0x90}, QueueSize)
	f := newFixture(t, func(c *Config) {
		l := DefaultLimits()
		l.PrivateItems = 5
		c.Limits = &l
		c.Store = slowItems{KV: c.Store, queues: [][]byte{q}, delay: 20 * time.Millisecond}
	})
	f.create(t, f.peer(1), 0, false, 0)
	var (
		wg     sync.WaitGroup
		stored atomic.Int32
	)
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st, _, err := f.srv.Deposit(f.otherPeer(2), Deposit{Req: 1, Queue: q, Blob: []byte{byte(i)}})
			switch {
			case err != nil:
				t.Errorf("deposit: %v", err)
			case st == StatusStored:
				stored.Add(1)
			case st != StatusFull:
				t.Errorf("status %d", st)
			}
		}()
	}
	wg.Wait()
	left, err := f.kv.Scan(itemPrefix(q), 100)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Load() != 5 || len(left) != 5 {
		t.Fatalf("%d stored, %d blobs in the store, want 5 and 5", stored.Load(), len(left))
	}
}
