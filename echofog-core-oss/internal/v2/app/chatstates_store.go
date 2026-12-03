package app

import (
	"encoding/binary"
	"encoding/hex"
	"sort"

	"github.com/echofog/echofog-core/internal/v2/store"
)

// The delivery state of own messages used to live in memory only, so after a restart every message the
// node sent showed as waiting. "Delivered" is the one state that is final and never a guess, so it alone is
// written to the store: one record per event, key deliveredPrefix+event, value a counter that keeps the order,
// bounded by maxTracked like the memory copy. Beside it: readPrefix+event, present when the peer read it, and
// sentPrefix+message id, the order counter, the recipient and the event, so a receipt that comes after a
// restart still finds its message.
const (
	deliveredPrefix = "ds/"
	readPrefix      = "dr/"
	sentPrefix      = "sm/"
)

// maxSends bounds the chat/2 messages remembered for one event.
const maxSends = 4

// NewChatStatesKV is NewChatStates whose "delivered" and "read" marks survive a restart; kv nil keeps them in memory only.
func NewChatStatesKV(kv store.KV) *ChatStates {
	s := NewChatStates()
	if kv == nil {
		return s
	}
	s.kv = kv
	s.load()
	return s
}

// scan calls fn for every record under prefix.
func (s *ChatStates) scan(prefix string, fn func(name string, key, value []byte)) {
	var start []byte
	for {
		page, err := s.kv.ScanFrom([]byte(prefix), start, store.MaxScanLimit)
		if err != nil || len(page) == 0 {
			return
		}
		for _, e := range page {
			start = e.Key
			fn(string(e.Key[len(prefix):]), e.Key, e.Value)
		}
		if len(page) < store.MaxScanLimit {
			return
		}
	}
}

func (s *ChatStates) load() {
	type rec struct {
		seq       uint64
		event     string
		delivered bool
		msg       [16]byte
		to        [32]byte
	}
	var recs []rec
	s.scan(deliveredPrefix, func(name string, key, v []byte) {
		if len(v) != 8 {
			_ = s.kv.Delete(key)
			return
		}
		recs = append(recs, rec{seq: binary.BigEndian.Uint64(v), event: name, delivered: true})
	})
	s.scan(sentPrefix, func(name string, key, v []byte) {
		id, err := hex.DecodeString(name)
		if err != nil || len(id) != 16 || len(v) <= 40 {
			_ = s.kv.Delete(key)
			return
		}
		recs = append(recs, rec{seq: binary.BigEndian.Uint64(v), event: string(v[40:]), msg: [16]byte(id), to: [32]byte(v[8:40])})
	})
	sort.Slice(recs, func(i, j int) bool { return recs[i].seq < recs[j].seq })
	for _, r := range recs { // beyond the bound the oldest go, in the store too
		s.seq = max(s.seq, r.seq)
		if _, seen := s.state[r.event]; !seen {
			s.addLocked(r.event, StateOffline)
		}
		if r.delivered {
			s.state[r.event] = StateDelivered
			continue
		}
		s.noteLocked(r.msg, r.event)
		s.to[r.msg] = r.to
	}
	s.scan(readPrefix, func(name string, key, _ []byte) {
		if s.state[name] != StateDelivered {
			_ = s.kv.Delete(key)
			return
		}
		s.state[name] = StateRead
	})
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

// forgetLocked drops the saved marks of an event that left the tracker; the caller holds s.mu.
func (s *ChatStates) forgetLocked(event string) {
	if s.kv != nil {
		_ = s.kv.Delete([]byte(deliveredPrefix + event))
		_ = s.kv.Delete([]byte(readPrefix + event))
	}
}

func (s *ChatStates) persistReadLocked(event string) {
	if s.kv != nil {
		_ = s.kv.Put([]byte(readPrefix+event), []byte{1})
	}
}

func (s *ChatStates) persistSentLocked(msg [16]byte, to [32]byte, event string) {
	if s.kv == nil {
		return
	}
	s.seq++
	v := binary.BigEndian.AppendUint64(nil, s.seq)
	v = append(append(v, to[:]...), event...)
	_ = s.kv.Put([]byte(sentPrefix+hex.EncodeToString(msg[:])), v)
}

func (s *ChatStates) forgetSentLocked(msg [16]byte) {
	if s.kv != nil {
		_ = s.kv.Delete([]byte(sentPrefix + hex.EncodeToString(msg[:])))
	}
}
