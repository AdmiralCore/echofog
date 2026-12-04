package mailbox

import (
	"context"
	"testing"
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
