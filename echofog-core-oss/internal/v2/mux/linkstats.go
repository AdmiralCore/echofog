package mux

import "time"

// What a link tells of itself, for the statistics of a call.

// CarrierStats is what a carrier knows of its connection: the congestion window and what is in
// flight, bytes, and the packets it declared lost since it started.
type CarrierStats struct {
	CwndBytes     uint64
	InflightBytes uint64
	LostPackets   uint64
}

// CarrierStatser is implemented by a carrier that knows them (optional). A carrier that wraps
// another forwards it: CarrierStats() (mux.CarrierStats, bool) { return mux.CarrierStatsOf(c.Carrier) }.
type CarrierStatser interface {
	CarrierStats() (CarrierStats, bool)
}

// CarrierStatsOf is what c knows of its connection; false when it tells nothing.
func CarrierStatsOf(c any) (CarrierStats, bool) { return CarrierStats{}, false }

// DatagramQueuer is implemented by a carrier with a send queue of its own for datagrams (optional):
// how many wait now, and the most that did since the last call.
type DatagramQueuer interface {
	DatagramQueue() (now, peak int)
}

// DatagramQueue is the connection's (DatagramQueuer).
func (c *Conn) DatagramQueue() (now, peak int) { return 0, 0 }

// LinkInfo is what a session knows of the path it sends on now.
type LinkInfo struct {
	PathID uint64
	Kind   PathKind
	// RTT is the path's last measured round trip, MinRTT the lowest measured on it (0: none yet).
	RTT, MinRTT time.Duration
	// Carrier is what the path's carrier knows of its connection, when HasCarrier.
	Carrier    CarrierStats
	HasCarrier bool
	// Queue and QueuePeak are the carrier's datagram send queue (DatagramQueuer).
	Queue, QueuePeak int
	// Loss is what the path's carrier lost inside itself, ReceiveDropped what the session's
	// receive queue had no room for.
	Loss           DatagramLoss
	ReceiveDropped uint64
}

// LinkInfo tells of the active path; false without one. It starts the queue's next peak.
func (s *Session) LinkInfo() (LinkInfo, bool) { return LinkInfo{}, false }
