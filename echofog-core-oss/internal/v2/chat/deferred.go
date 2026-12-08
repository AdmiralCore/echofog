package chat

import (
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/echofog/echofog-core/internal/v2/store"
)

// A queue may be announced by somebody whose request is not taken yet, and the sender announces it once
// (AnnounceQueueTo). The last announcement of such an account is kept aside: it is used once the account is a contact,
// dropped when it is blocked, and gone when the queue ends.

const (
	deferredPrefix = "pq:"
	// maxDeferred bounds the accounts whose announcement waits; the one that ends first makes room.
	maxDeferred = 256
)

func deferredKey(node [32]byte) []byte { return []byte(deferredPrefix + hex.EncodeToString(node[:])) }

// deferredQueue is an announcement that waits: the queue and the device that announced it.
type deferredQueue struct {
	MailTarget
	Device [32]byte
}

// announcedQueue takes the announcement of a queue that has not ended.
func (s *Service) announcedQueue(node, device [32]byte, t MailTarget) {
	switch {
	case s.cfg.IsBlocked != nil && s.cfg.IsBlocked(node):
		_ = s.cfg.Store.Delete(deferredKey(node))
	case s.Contact(node):
		_ = s.cfg.Store.Delete(deferredKey(node))
		s.keepQueue(node, device, t)
	default:
		s.deferQueue(node, deferredQueue{t, device})
	}
}

// keepQueue puts the queue into use for the account and for the device that announced it (the
// envelope of a device goes to its own queue), unless a later one is there.
func (s *Service) keepQueue(node, device [32]byte, t MailTarget) {
	if old, ok := s.cfg.MailDir.Get(node); !ok || !t.NotAfter.Before(old.NotAfter) {
		_ = s.cfg.MailDir.Put(node, t)
	}
	dk := MailDeviceKey(node, device)
	if old, ok := s.cfg.MailDir.Get(dk); !ok || !t.NotAfter.Before(old.NotAfter) {
		_ = s.cfg.MailDir.Put(dk, t)
		if !ok || old.Queue != t.Queue || old.Relay != t.Relay {
			s.RetryNow(&node) // what waits for this device goes now
		}
	}
}

func (s *Service) deferQueue(node [32]byte, t deferredQueue) {
	val, err := json.Marshal(t)
	if err != nil {
		return
	}
	n, known := 0, false
	var first []byte
	var ends time.Time
	_ = s.scan(deferredPrefix, func(e store.Entry) {
		n++
		known = known || string(e.Key) == string(deferredKey(node))
		var o MailTarget
		_ = json.Unmarshal(e.Value, &o)
		if first == nil || o.NotAfter.Before(ends) {
			first, ends = append([]byte(nil), e.Key...), o.NotAfter
		}
	})
	if !known && n >= maxDeferred {
		_ = s.cfg.Store.Delete(first)
	}
	_ = s.cfg.Store.Put(deferredKey(node), val)
}

// settleDeferred looks again at the announcement kept for node.
func (s *Service) settleDeferred(node [32]byte) {
	if s.cfg.MailDir == nil || s.cfg.IsContact == nil {
		return
	}
	val, err := s.cfg.Store.Get(deferredKey(node))
	if err != nil {
		return
	}
	var t deferredQueue
	switch {
	case json.Unmarshal(val, &t) != nil || !s.cfg.Now().Before(t.NotAfter):
	case s.cfg.IsBlocked != nil && s.cfg.IsBlocked(node):
	case s.cfg.IsContact(node):
		s.keepQueue(node, t.Device, t.MailTarget)
	default:
		return
	}
	_ = s.cfg.Store.Delete(deferredKey(node))
}

func (s *Service) settleAllDeferred() {
	var nodes [][32]byte
	_ = s.scan(deferredPrefix, func(e store.Entry) {
		if raw, err := hex.DecodeString(string(e.Key[len(deferredPrefix):])); err == nil && len(raw) == 32 {
			nodes = append(nodes, [32]byte(raw))
		}
	})
	for _, n := range nodes {
		s.settleDeferred(n)
	}
}
