package mailbox

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"time"

	"github.com/echofog/echofog-core/internal/v2/store"
)

func (s *Server) totalLocked(public bool) (counter, error) {
	raw, err := s.cfg.Store.Get(totalsKey(public))
	if errors.Is(err, store.ErrNotFound) {
		return counter{}, nil
	}
	if err != nil {
		return counter{}, err
	}
	return parseCounter(raw)
}

func (s *Server) addTotalLocked(public bool, items, bytes int64) error {
	c, err := s.totalLocked(public)
	if err != nil {
		return err
	}
	if int64(c.Items)+items < 0 || int64(c.Bytes)+bytes < 0 {
		s.noteUnderflow("relay totals", items, bytes)
	}
	c.Items = uint64(max(int64(c.Items)+items, 0))
	c.Bytes = uint64(max(int64(c.Bytes)+bytes, 0))
	return s.cfg.Store.Put(totalsKey(public), encodeCounter(c))
}

// ---- daily quota ----------------------------------------------------------------------------

func (s *Server) opaque(tag string, raw []byte) []byte {
	mac := hmac.New(sha256.New, s.salt[:])
	mac.Write([]byte(tag))
	mac.Write([]byte{0})
	mac.Write(raw)
	return mac.Sum(nil)
}

func quotaKey(tag string, opaque []byte, day uint64) []byte {
	b := make([]byte, 0, 2+len(opaque)+8)
	b = append(b, tag...)
	b = append(b, '/')
	b = append(b, opaque...)
	return binary.BigEndian.AppendUint64(b, day)
}

// noAddress is the one unit of every session whose address the relay cannot see (a session that came through
// a relay). It has the quota of one network: several honest senders do not starve each other, and all the
// keys anybody can make get no more there than from one subnet.
const noAddress = "no address"

// diversityUnit is the network of the peer's address, on whatever path the address is known.
func diversityUnit(p Peer) string {
	if !p.Remote.IsValid() {
		return ""
	}
	addr := p.Remote.Addr().Unmap()
	if addr.Is4() {
		if pr, err := addr.Prefix(24); err == nil {
			return pr.String()
		}
	} else if pr, err := addr.Prefix(32); err == nil {
		return pr.String()
	}
	return ""
}

func (s *Server) quotaKeys(p Peer, day uint64) (node, unit []byte) {
	node = quotaKey("u", s.opaque("mailbox-node", p.Node[:]), day)
	// A key costs nothing, so a second count goes by where the peer is. A listed anchor cannot be made up:
	// without an address it stays out of the shared wallet, which it would otherwise empty for everybody.
	u := diversityUnit(p)
	if u == "" && (s.cfg.IsKnownAnchor == nil || !s.cfg.IsKnownAnchor(p.Node)) {
		u = noAddress
	}
	if u != "" {
		unit = quotaKey("v", s.opaque("mailbox-network", []byte(u)), day)
	}
	return node, unit
}

func (s *Server) quotaAllowsLocked(now time.Time, p Peer, items, bytes uint64) bool {
	nodeKey, unitKey := s.quotaKeys(p, uint64(now.Unix()/86400))
	times := uint64(1)
	if s.cfg.IsKnownAnchor != nil && s.cfg.IsKnownAnchor(p.Node) {
		times = KnownAnchorFactor
	}
	ok := func(key []byte, factor uint64) bool {
		factor *= times
		if key == nil {
			return true
		}
		c, err := s.readQuotaLocked(key)
		if err != nil {
			return false
		}
		return c.Items+items <= uint64(s.lim.QuotaItemsPerDay)*factor &&
			c.Bytes+bytes <= uint64(s.lim.QuotaBytesPerDay)*factor
	}
	return ok(nodeKey, 1) && ok(unitKey, uint64(s.lim.QuotaFactor))
}

func (s *Server) quotaAddLocked(now time.Time, p Peer, items, bytes uint64) error {
	nodeKey, unitKey := s.quotaKeys(p, uint64(now.Unix()/86400))
	for _, key := range [][]byte{nodeKey, unitKey} {
		if key == nil {
			continue
		}
		c, err := s.readQuotaLocked(key)
		if err != nil {
			return err
		}
		c.Items += items
		c.Bytes += bytes
		if err := s.cfg.Store.PutTTL(key, encodeCounter(c), 2*24*time.Hour); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) readQuotaLocked(key []byte) (counter, error) {
	raw, err := s.cfg.Store.Get(key)
	if errors.Is(err, store.ErrNotFound) {
		return counter{}, nil
	}
	if err != nil {
		return counter{}, err
	}
	return parseCounter(raw)
}

// subRecord takes items and bytes off a queue record, clamping at zero and counting a clamp.
func (s *Server) subRecord(rec *queueRecord, items, bytes int64) {
	if items > int64(rec.Count) || bytes > rec.Bytes {
		s.noteUnderflow("queue record", items, bytes)
	}
	rec.Count = clampSub(rec.Count, uint32(items))
	rec.Bytes -= bytes
	if rec.Bytes < 0 {
		rec.Bytes = 0
	}
}

func (s *Server) noteUnderflow(what string, items, bytes int64) {
	s.underflows.Add(1)
	s.log.Error("mailbox counter would go below zero; clamped", "counter", what, "items", items, "bytes", bytes)
}

// UnderflowErrors reports how often a counter was asked to go below zero.
func (s *Server) UnderflowErrors() uint64 { return s.underflows.Load() }

func clampSub(v uint32, n uint32) uint32 {
	if n >= v {
		return 0
	}
	return v - n
}
