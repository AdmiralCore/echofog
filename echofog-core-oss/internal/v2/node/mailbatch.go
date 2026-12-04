package node

import (
	"context"

	"github.com/echofog/echofog-core/internal/v2/chat"
)

// mailTaker is what takes the letters fetched from a mailbox.
type mailTaker interface {
	ReceiveItem(ctx context.Context, envelope []byte) bool
}

// batchTaker takes the letters of one fetch together and puts the call signals first.
type batchTaker interface {
	ReceiveFetched(ctx context.Context, envelopes [][]byte, stored []uint64) []bool
}

// the chat takes batches: a change of the signature of ReceiveFetched must not pass unnoticed
var _ batchTaker = (*chat.Service)(nil)

// mailBatch hands the letters of one answer of an anchor to svc: all together when it takes them so,
// one by one otherwise. The answer says of each letter whether it may be acknowledged.
func mailBatch(svc mailTaker) func(context.Context, [][]byte, []uint64) []bool {
	if b, ok := svc.(batchTaker); ok {
		return b.ReceiveFetched
	}
	return func(ctx context.Context, envelopes [][]byte, _ []uint64) []bool {
		ack := make([]bool, len(envelopes))
		for i, e := range envelopes {
			ack[i] = svc.ReceiveItem(ctx, e)
		}
		return ack
	}
}
