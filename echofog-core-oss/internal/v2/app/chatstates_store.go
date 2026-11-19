package app

import (
	"encoding/binary"
	"sort"

	"github.com/echofog/echofog-core/internal/v2/store"
)

// The delivery state of own messages used to live in memory only, so after a restart every message the
// node sent showed as waiting. "Delivered" is the one state that is final and never a guess, so it alone is
// written to the store: one record per event, key deliveredPrefix+event, value a counter that keeps the order,
// bounded by maxTracked like the memory copy.
const deliveredPrefix = "ds/"

// NewChatStatesKV is NewChatStates whose "delivered" marks survive a restart; kv nil keeps them in memory only.
func NewChatStatesKV(kv store.KV) *ChatStates {
	s := NewChatStates()
	if kv == nil {
		return s
	}
	s.kv = kv
	s.loadDelivered()
	return s
}

func (s *ChatStates) loadDelivered() {
	type rec struct {
		event string
		seq   uint64
	}
	var recs []rec
	var start []byte
	for {
		page, err := s.kv.ScanFrom([]byte(deliveredPrefix), start, store.MaxScanLimit)
		if err != nil || len(page) == 0 {
			break
		}
		for _, e := range page {
			start = e.Key
			if len(e.Value) != 8 {
				_ = s.kv.Delete(e.Key)
				continue
			}
			recs = append(recs, rec{string(e.Key[len(deliveredPrefix):]), binary.BigEndian.Uint64(e.Value)})
		}
		if len(page) < store.MaxScanLimit {
			break
		}
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].seq < recs[j].seq })
	for len(recs) > maxTracked { // more than the bound: the oldest go
		_ = s.kv.Delete([]byte(deliveredPrefix + recs[0].event))
		recs = recs[1:]
	}
	for _, r := range recs {
		s.order = append(s.order, r.event)
		s.state[r.event] = StateDelivered
		s.seq = max(s.seq, r.seq)
	}
}

// persistLocked writes the delivered mark of an event; the caller holds s.mu.
func (s *ChatStates) persistLocked(event string) {
	if s.kv == nil {
		return
	}
	s.seq++
	var v [8]byte
	binary.BigEndian.PutUint64(v[:], s.seq)
	_ = s.kv.Put([]byte(deliveredPrefix+event), v[:])
}

// forgetLocked drops the saved mark of an event that left the tracker; the caller holds s.mu.
func (s *ChatStates) forgetLocked(event string) {
	if s.kv != nil {
		_ = s.kv.Delete([]byte(deliveredPrefix + event))
	}
}
