package node_test

import (
	"context"
	"slices"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/node"
)

type itemTaker struct{ items []string }

func (i *itemTaker) ReceiveItem(_ context.Context, e []byte) bool {
	i.items = append(i.items, string(e))
	return string(e) != "later"
}

type batchTaker struct {
	itemTaker
	batches int
	stored  []uint64
}

func (b *batchTaker) ReceiveFetched(_ context.Context, es [][]byte, stored []uint64) []bool {
	b.batches, b.stored = b.batches+1, stored
	return []bool{false, true}
}

// A chat that takes a whole answer gets it whole, so that it can put the call signals first; one that
// does not gets the letters one by one.
func TestAChatThatTakesABatchGetsTheWholeAnswer(t *testing.T) {
	t.Parallel()
	letters := [][]byte{[]byte("later"), []byte("ring")}
	b := &batchTaker{}
	if ack := node.MailBatch(b)(context.Background(), letters, []uint64{5, 6}); !slices.Equal(b.stored, []uint64{5, 6}) || b.batches != 1 || len(b.items) != 0 || !slices.Equal(ack, []bool{false, true}) {
		t.Fatalf("batches %d, items %q, ack %v", b.batches, b.items, ack)
	}
	i := &itemTaker{}
	if ack := node.MailBatch(i)(context.Background(), letters, nil); !slices.Equal(i.items, []string{"later", "ring"}) || !slices.Equal(ack, []bool{false, true}) {
		t.Fatalf("items %q, ack %v", i.items, ack)
	}
}
