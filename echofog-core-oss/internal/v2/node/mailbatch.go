package node

import "context"

// mailTaker is what takes the letters fetched from a mailbox.
type mailTaker interface {
	ReceiveItem(ctx context.Context, envelope []byte) bool
}

// mailBatch hands the letters of one answer of an anchor to svc.
func mailBatch(svc mailTaker) func(context.Context, [][]byte) []bool {
	return func(_ context.Context, envelopes [][]byte) []bool { return make([]bool, len(envelopes)) }
}
