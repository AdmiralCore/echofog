package mailbox

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/store"
)

func TestTheTimeABlobWasStoredGoesWithIt(t *testing.T) {
	blobs := [][]byte{[]byte("one"), []byte("two")}
	ctx := WithStored(context.Background(), blobs, []uint64{100, 200})
	for i, want := range []int64{100, 200} {
		if at, ok := StoredAt(ctx, blobs[i]); !ok || at.Unix() != want {
			t.Errorf("blob %d: %v %v", i, at, ok)
		}
	}
	if _, ok := StoredAt(ctx, []byte("one")); ok {
		t.Error("another slice with the same bytes was found")
	}
}

func TestTheReceiverHandsTheStoredTimeToTheHandler(t *testing.T) {
	w := newWorld(t)
	tw, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tw.Destroy)
	st, err := store.Open(store.Options{Dir: t.TempDir(), Key: tw.Account.StorageKey()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var at []time.Time
	r, err := NewReceiver(ReceiverConfig{
		Store: st.Store("v2/mailbox/client"), Dial: w.n,
		Anchors: func() [][32]byte { return [][32]byte{w.m.device} },
		Now:     w.clock.Now, Wait: time.Second,
		Handle: func(ctx context.Context, blob []byte) bool {
			t, _ := StoredAt(ctx, blob)
			at = append(at, t)
			return true
		},
		Announce: func(QueueRef) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	s := &Sender{Dial: w.n}
	if st, err := s.Deposit(context.Background(), w.f.device, w.target(r.Queues()[0].Queue[:]), []byte("when")); err != nil || st != StatusStored {
		t.Fatalf("deposit: %d %v", st, err)
	}
	if err := r.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(at) != 1 || at[0].IsZero() {
		t.Fatalf("stored at %v", at)
	}
}
