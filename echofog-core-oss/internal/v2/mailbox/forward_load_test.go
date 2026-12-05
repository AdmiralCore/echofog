package mailbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"io"
	"slices"
	"sync"
	"testing"
	"time"
)

// forwardedAtOnce hands M 200 deposits of 20 queues at once, as two forwarding relays do, and
// returns how long the answers took, shortest first.
func forwardedAtOnce(t *testing.T) (tooks []time.Duration) {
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
			tooks = append(tooks, took)
		}(i)
	}
	close(start)
	wg.Wait()
	slices.Sort(tooks)
	return tooks
}

// An anchor that gets two hundred forwarded deposits at once from two relays answers each of them
// within the time a forwarding relay waits for it.
func TestTwoHundredForwardedDepositsAreAnsweredInTime(t *testing.T) {
	took := forwardedAtOnce(t)
	t.Logf("200 forwarded deposits: median %v, longest %v", took[len(took)/2], took[len(took)-1])
	if last := took[len(took)-1]; last >= ForwardWait {
		t.Fatalf("the longest answer took %v, a forwarding relay waits %v", last, ForwardWait)
	}
}
