package mailbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"sync"
	"testing"
	"time"
)

// One sealed body forwarded many times at once is one item: its repeats wait for the first while
// the blob of the first is being written.
func TestOneForwardedBodyDepositedAtOnceIsOneItem(t *testing.T) {
	q := bytes.Repeat([]byte{0x90}, QueueSize)
	f := newFixture(t, func(c *Config) { c.Store = slowItems{KV: c.Store, queues: [][]byte{q}, delay: 50 * time.Millisecond} })
	f.create(t, f.peer(1), 0, false, 0)
	eph := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, eph); err != nil {
		t.Fatal(err)
	}
	dep := Deposit{Req: 1, Queue: q, Blob: []byte("letter")}
	sealed, err := SealForward(eph, f.hs.Public().Key(), dep.Append(nil))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st, err := f.srv.Forward(context.Background(), f.otherPeer(2), Forward{Req: 1, Relay: f.self[:], Sealed: sealed})
			if err != nil || st != StatusStored {
				t.Errorf("forward: status %d, %v", st, err)
			}
		}()
	}
	wg.Wait()
	left, err := f.kv.Scan(itemPrefix(q), 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 {
		t.Fatalf("one body made %d items", len(left))
	}
}

// A queue that ends while a blob is being written does not take that blob for one of its items: it
// is not counted yet. Its deposit finds the queue gone and takes the blob back.
func TestAQueueThatEndsLeavesWhatIsBeingWrittenToItsDeposit(t *testing.T) {
	q := bytes.Repeat([]byte{0x90}, QueueSize)
	held, begun := make(chan struct{}), make(chan struct{}, 1)
	f := newFixture(t, func(c *Config) { c.Store = slowItems{KV: c.Store, queues: [][]byte{q}, held: held, begun: begun} })
	f.create(t, f.peer(1), 1, false, 0)
	done := make(chan uint32, 1)
	go func() {
		st, _, err := f.srv.Deposit(f.otherPeer(2), Deposit{Req: 1, Queue: q, Blob: []byte("letter")})
		if err != nil {
			t.Errorf("deposit: %v", err)
		}
		done <- st
	}()
	<-begun
	f.clock.Advance(25 * time.Hour)
	f.srv.mu.Lock()
	_, err := f.srv.loadQueueLocked(q, f.clock.Now()) // ends the queue
	f.srv.mu.Unlock()
	if err == nil {
		t.Error("the queue did not end")
	}
	if n := f.srv.UnderflowErrors(); n != 0 {
		t.Errorf("the end of the queue took %d counts that were never made", n)
	}
	if left, err := f.kv.Scan(itemPrefix(q), 10); err != nil || len(left) != 1 {
		t.Errorf("the blob being written: %d in the store, %v", len(left), err)
	}
	close(held)
	if st := <-done; st != StatusUnknownQueue {
		t.Errorf("a deposit to a queue that ended: status %d", st)
	}
	if left, err := f.kv.Scan(itemPrefix(q), 10); err != nil || len(left) != 0 {
		t.Errorf("%d blobs left, %v", len(left), err)
	}
	f.srv.mu.Lock()
	defer f.srv.mu.Unlock()
	if total, err := f.srv.totalLocked(false); err != nil || total.Items != 0 || total.Bytes != 0 || len(f.srv.writing) != 0 {
		t.Errorf("left: totals %+v, marks %d, %v", total, len(f.srv.writing), err)
	}
}
