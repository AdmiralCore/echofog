package chat

import (
	"crypto/sha256"
	"slices"
	"time"

	"github.com/echofog/echofog-core/internal/v2/dht"
)

// Fan-out to the devices of an account (MULTIDEVICE-4, MULTIDEVICE-SPEC-1 step 3). A message is one
// item, the one the user sees; it goes to the first device of the recipient as before. For every other
// device the list vouches for (at most maxFanout in all) a copy item is made: the same plaintext, the
// ratchet session of that device, the queue that device announced, the same message ID on the wire.
// The copies are not shown. The message counts as delivered at the first confirmation of any device,
// and the envelope of every other device goes on to its own queue regardless.

// copyID is the key of the copy of an item for a device.
func copyID(id [16]byte, device [32]byte) [16]byte {
	h := sha256.New()
	h.Write([]byte("echofog/chat/copy\x00"))
	h.Write(id[:])
	h.Write(device[:])
	return [16]byte(h.Sum(nil)[:16])
}

// fanOut makes the copies of it for the other devices of its account, once.
func (s *Service) fanOut(it *item, res *dht.Resolved) {
	s.mu.Lock()
	if len(it.Only) == 32 || it.Pin || it.Fanned || it.Recovery || it.Space || it.Wire || it.Sync || it.Receipt || len(it.Plain) == 0 || !it.active() {
		s.mu.Unlock()
		return
	}
	var devs [][32]byte
	for _, p := range res.Prekeys {
		if p == nil || !p.VouchedBy(res.Devices) || p.DeviceID == it.Device || slices.Contains(devs, p.DeviceID) {
			continue
		}
		if len(devs)+1 < maxFanout {
			devs = append(devs, p.DeviceID)
		}
	}
	it.Multi = len(devs) > 0
	now := s.cfg.Now()
	complete := true
	made := false
	for _, dev := range devs {
		id := copyID(it.ID, dev)
		if _, ok := s.items[id]; ok {
			continue
		}
		c := &item{ID: id, Msg: it.ID, Pin: true, To: it.To, Plain: it.Plain, Device: dev, State: StateWaiting,
			Next: now.UnixNano(), Control: it.Control, Call: it.Call, Created: it.Created, Until: it.Until}
		if !s.admitLocked(c) {
			complete = false // the outbox is full: the rest are made at the next attempt
			break
		}
		s.seq++
		c.Seq = s.seq
		s.items[id] = c
		s.hidden.Store(id, true)
		s.addLocked(c)
		s.persistOrLog(c)
		made = true
	}
	if complete {
		it.Fanned = true
	}
	s.persistOrLog(it)
	to := it.To
	s.mu.Unlock()
	if made {
		s.notifyAccount(to)
	}
}

// hasCopies says whether the message has copies for other devices.
func (s *Service) hasCopies(msg [16]byte) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.items {
		if c.Pin && c.Msg == msg {
			return true
		}
	}
	return false
}

// familyConfirmed tells the user that a device of the account has the message; the envelopes for
// the other devices are not stopped.
func (s *Service) familyConfirmed(msg [16]byte, to [32]byte) {
	s.mu.Lock()
	it := s.items[msg]
	if it == nil || it.To != to || it.Fam || it.Pin || it.State == StateFailed {
		s.mu.Unlock()
		return
	}
	it.Fam = true
	s.persistOrLog(it)
	id, was := it.ID, it.State == StateDelivered
	s.mu.Unlock()
	if !was {
		s.dlOut(it, "receipt", "", "family")
		s.emitStatus(id, StateDelivered)
	}
}

// deviceConfirmed takes the receipt of one device for a message: the copy for it is done, and the
// message is delivered.
func (s *Service) deviceConfirmed(mid [16]byte, node, device [32]byte) {
	s.mu.Lock()
	var c *item
	for _, o := range s.items {
		if o.Pin && o.Msg == mid && o.To == node && o.Device == device && o.active() {
			c = o
			break
		}
	}
	s.mu.Unlock()
	if c != nil {
		s.passed(node, device, c.Seq) // Seq does not change once the item is made
		s.set(c, StateDelivered, time.Time{})
	}
}
