package mux

import "time"

// What a link tells of itself, for the statistics of a call.

// CarrierStats is what a carrier knows of its connection: the congestion window and what is in
// flight, bytes, and the packets it declared lost since it started.
type CarrierStats struct {
	CwndBytes     uint64
	InflightBytes uint64
	LostPackets   uint64
	RTT           time.Duration // the connection's smoothed round trip (0: not known)
}

// CarrierStatser is implemented by a carrier that knows them (optional). A carrier that wraps
// another forwards it: CarrierStats() (mux.CarrierStats, bool) { return mux.CarrierStatsOf(c.Carrier) }.
type CarrierStatser interface {
	CarrierStats() (CarrierStats, bool)
}

// CarrierStatsOf is what c knows of its connection; false when it tells nothing.
func CarrierStatsOf(c any) (CarrierStats, bool) {
	if s, ok := c.(CarrierStatser); ok {
		return s.CarrierStats()
	}
	return CarrierStats{}, false
}

// DatagramQueuer is implemented by a carrier with a send queue of its own for datagrams (optional):
// how many wait now, and the most that did since the last call.
type DatagramQueuer interface {
	DatagramQueue() (now, peak int)
}

// DatagramQueue is the connection's (DatagramQueuer).
func (c *Conn) DatagramQueue() (now, peak int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now, peak = len(c.dgramQ), c.dgramPeak
	c.dgramPeak = now
	return now, peak
}

// CarrierNamer is implemented by a carrier that knows what carries it (optional): "noise3",
// "reality2-quic", "reality2-tcp" or "ws2". A relayed path's is that of the connection to the
// relay. A carrier that wraps another forwards it.
type CarrierNamer interface {
	CarrierName() string
}

// CarrierNameOf is the name of c's carrier, "" when it tells none.
func CarrierNameOf(c any) string {
	if n, ok := c.(CarrierNamer); ok {
		return n.CarrierName()
	}
	return ""
}

// CarrierName is the carrier the connection travels in (CarrierNamer).
func (c *Conn) CarrierName() string {
	if n := c.carrierName.Load(); n != nil {
		return *n
	}
	return ""
}

// SetCarrierName names the carrier the connection travels in; call it before the connection is
// handed on.
func (c *Conn) SetCarrierName(name string) { c.carrierName.Store(&name) }

// LinkInfo is what a session knows of the path it sends on now.
type LinkInfo struct {
	PathID uint64
	Kind   PathKind
	// RTT is the path's last measured round trip, MinRTT the lowest measured on it (0: none yet).
	RTT, MinRTT time.Duration
	// Carrier is what the path's carrier knows of its connection, when HasCarrier.
	Carrier     CarrierStats
	CarrierName string
	HasCarrier  bool
	// Queue and QueuePeak are the carrier's datagram send queue (DatagramQueuer).
	Queue, QueuePeak int
	// Loss is what the path's carrier lost inside itself, ReceiveDropped what the session's
	// receive queue had no room for.
	Loss           DatagramLoss
	ReceiveDropped uint64
}

// LinkInfo tells of the active path; false without one. It starts the queue's next peak.
func (s *Session) LinkInfo() (LinkInfo, bool) {
	select {
	case <-s.done:
		return LinkInfo{}, false
	default:
	}
	s.mu.Lock()
	p := s.active
	if p == nil {
		s.mu.Unlock()
		return LinkInfo{}, false
	}
	info := LinkInfo{PathID: p.id, Kind: p.kind, RTT: p.rtt, MinRTT: p.minRTT, ReceiveDropped: s.stats.DatagramsDropped}
	c := p.carrier
	s.mu.Unlock()
	// the carrier takes its own locks: ask it outside the session's
	info.Carrier, info.HasCarrier = CarrierStatsOf(c)
	if q, ok := c.(DatagramQueuer); ok {
		info.Queue, info.QueuePeak = q.DatagramQueue()
	}
	info.Loss = LossOf(c)
	info.CarrierName = CarrierNameOf(c)
	return info, true
}

// PathRTT is the active path's round trip; false without a path or before it was measured.
func (s *Session) PathRTT() (time.Duration, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == nil || s.active.rtt <= 0 {
		return 0, false
	}
	return s.active.rtt, true
}

// ActivePath names the path the session sends on; false without one.
func (s *Session) ActivePath() (id uint64, kind PathKind, ok bool) {
	select {
	case <-s.done:
		return 0, 0, false
	default:
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == nil {
		return 0, 0, false
	}
	return s.active.id, s.active.kind, true
}
