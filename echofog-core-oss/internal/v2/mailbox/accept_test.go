package mailbox

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/store"
)

// failingKV fails the next reads of one key.
type failingKV struct {
	store.KV
	key  []byte
	left atomic.Int32
}

func (f *failingKV) Get(k []byte) ([]byte, error) {
	if bytes.Equal(k, f.key) && f.left.Add(-1) >= 0 {
		return nil, errors.New("the disk did not answer")
	}
	return f.KV.Get(k)
}

// A read of the store that failed refuses the request: the queue is not named unknown, so the
// recipient keeps it and gets the letter in it.
func TestAFailedReadOfAQueueDoesNotLoseItsLetter(t *testing.T) {
	w := newWorld(t)
	r, rec := w.receiver(t, nil, nil)
	if err := r.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	q := r.Queues()[0]
	w.deposit(t, q, "the only letter")
	kv := &failingKV{KV: w.m.fx.srv.cfg.Store, key: queueKey(q.Queue[:])}
	w.m.fx.srv.cfg.Store = kv
	kv.left.Store(1)
	if err := r.Tick(context.Background()); err == nil {
		t.Fatal("a round over a failed read is a failure")
	}
	for range 2 {
		_ = r.Tick(context.Background())
	}
	if rec.count() != 1 || r.Queues()[0].Queue != q.Queue {
		t.Fatalf("%d letters, queue kept: %v", rec.count(), r.Queues()[0].Queue == q.Queue)
	}
}

// hanging answers no dial of one anchor.
type hanging struct {
	Dialer
	dead [32]byte
}

func (h hanging) Dial(ctx context.Context, anchor [32]byte) (Conn, error) {
	if anchor == h.dead {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return h.Dialer.Dial(ctx, anchor)
}

// Queues that are due on an anchor that does not answer do not hold up the letters of the other.
func TestRunReadsAnAnchorWhileTheOtherDoesNotAnswer(t *testing.T) {
	w, r, rec, anchors := twoAnchors(t, nil)
	*anchors = [][32]byte{w.f.device, w.m.device}
	if err := r.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	var q QueueRef
	for _, c := range r.Queues() {
		if c.Relay == w.m.device {
			q = c
		}
	}
	w.deposit(t, q, "waiting on the second")
	w.clock.Advance(29 * time.Hour) // the private queues are due
	r.cfg.Dial = hanging{Dialer: r.cfg.Dial, dead: w.f.device}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.Run(ctx) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("Run did not end")
		}
	}()
	waitFor(t, "the letter of the anchor that answers", func() bool {
		rec.mu.Lock()
		defer rec.mu.Unlock()
		return len(rec.blobs) == 1
	})
	waitFor(t, "the new private queue on the anchor that answers", func() bool {
		return slices.ContainsFunc(r.Queues(), func(c QueueRef) bool { return c.Relay == w.m.device && c.Queue != q.Queue })
	})
}
