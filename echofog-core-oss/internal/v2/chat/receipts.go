package chat

import (
	mrand "math/rand/v2"
	"slices"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// Delivery receipts wait a moment and go together (services.md 4.4): one that left the instant a letter came
// would tie the two accounts together for whoever carries both. A receipt lost with the process is made again
// when the sender repeats its letter.
const (
	receiptWaitMin  = time.Second
	receiptWaitSpan = 2 * time.Second
)

// heldReceipt is what waits to be confirmed to one account.
type heldReceipt struct {
	ids [][]byte
	due time.Time
}

// receipt tells the sender its letter arrived: the only confirmation for one that went through a
// mailbox.
func (s *Service) receipt(node [32]byte, id [16]byte) {
	s.dlConfirm(node, id)
	var wait time.Duration
	if s.cfg.ReceiptDelay != nil {
		wait = s.cfg.ReceiptDelay()
	} else {
		wait = receiptWaitMin + mrand.N(receiptWaitSpan)
	}
	s.mu.Lock()
	h := s.held[node]
	if h == nil {
		h = &heldReceipt{due: s.cfg.Now().Add(wait)}
		if s.held == nil {
			s.held = map[[32]byte]*heldReceipt{}
		}
		s.held[node] = h
		if wait > 0 {
			time.AfterFunc(wait, s.notify) // the dispatcher sends it; no later than its next tick
		}
	}
	if !slices.ContainsFunc(h.ids, func(had []byte) bool { return [16]byte(had) == id }) {
		h.ids = append(h.ids, slices.Clone(id[:]))
	}
	now := wait <= 0 || len(h.ids) >= chatpb.MaxReceiptIDs
	if now {
		delete(s.held, node)
	}
	s.mu.Unlock()
	if now {
		s.sendReceipt(node, h.ids)
	}
}

// sendDueReceipts queues the receipts that have waited long enough.
func (s *Service) sendDueReceipts() {
	now := s.cfg.Now()
	due := map[[32]byte][][]byte{}
	s.mu.Lock()
	for node, h := range s.held {
		if !h.due.After(now) {
			due[node] = h.ids
			delete(s.held, node)
		}
	}
	s.mu.Unlock()
	for node, ids := range due {
		s.sendReceipt(node, ids)
	}
}

func (s *Service) sendReceipt(node [32]byte, ids [][]byte) {
	m := &chatpb.PersonalMessageProto{Control: &chatpb.Control{Kind: &chatpb.Control_Delivered{Delivered: &chatpb.Receipt{Ids: ids}}}}
	_, _ = s.enqueue(node, m, false)
}
