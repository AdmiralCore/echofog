package chat

import "context"

// pendingPrefix: pend:<hash of device and ID> -> the text of a letter the application has not taken.
const pendingPrefix = "pend:"

// ReceiveBatch handles the envelopes of one fetch and says for each whether it may be acknowledged.
func (s *Service) ReceiveBatch(ctx context.Context, envelopes [][]byte) []bool {
	return make([]bool, len(envelopes))
}
