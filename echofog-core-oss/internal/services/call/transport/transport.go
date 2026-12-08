// Package transport is the port the call service uses to send and receive its frames.
//
// The call layer does not know the network stack: it names the kinds of call frames it has
// (signals and media datagrams), and the node supplies an adapter for its transport. That is what
// keeps internal/services/call free of the v1 network, so a v2 node can plug the call service in.
package transport

import (
	"time"

	"errors"

	"github.com/echofog/echofog-core/pkg/api/types"
)

// Kind is what a call frame carries.
type Kind uint8

const (
	// Signal is call signaling sent reliably: joins, tree manifests, heartbeats.
	Signal Kind = iota
	// SignalLossy is call signaling where late is as bad as lost (a NACK). The node may send it
	// as a datagram, so it does not queue behind the stream.
	SignalLossy
	// MediaAudio is voice and a stream's sound.
	MediaAudio
	// MediaVideo is video down a stream's distribution tree.
	MediaVideo
	// MediaAuth is the batch authenticator of media units (CALL_AUTH on call/2). A transport that
	// has no such frame never sends or receives it.
	MediaAuth
)

// Handler receives one inbound call frame; from is the transport peer it came from.
type Handler func(payload []byte, from types.PeerID) error

// FrameSender sends call frames to a peer: SendRawFrame reliably, SendUnreliableFrame best-effort.
// Both name the peer by identity, never by a transport-specific peer object.
type FrameSender interface {
	SendRawFrame(peer types.PeerID, kind Kind, payload []byte) error
	SendUnreliableFrame(peer types.PeerID, kind Kind, payload []byte) error
}

// Transport is what the call service needs from the node: the send side, and a place to register
// a handler for each kind of inbound frame.
type Transport interface {
	FrameSender
	RegisterFastFrameHandler(kind Kind, handler Handler)
}

// RelayAware is implemented by a transport that can tell which peers it reaches only through a
// relay circuit: the call layer then stretches the watchdogs for that extra hop.
type RelayAware interface {
	Relayed(peer types.PeerID) bool
}

// DirectLink is implemented by a transport that knows whether it already has a direct link to a
// peer, so the call layer does not ask for a connection it has.
type DirectLink interface {
	DirectLink(peer types.PeerID) bool
}

// LinkDrops counts the call datagrams this node lost on its own side of its links since it started.
type LinkDrops struct {
	Port    uint64 // the node's port for call media was full
	Session uint64 // a session's receive queue was full
	Carrier uint64 // lost inside the sessions' carriers, the queues of a relay circuit among them
	Rate    uint64 // over the rate admitted from one device
}

// DropCounter is implemented by a transport that counts what it lost.
type DropCounter interface {
	LinkDrops() LinkDrops
}

// PathInfo is what is known of the path a peer's media takes, for a stream's statistics.
type PathInfo struct {
	ID   uint64
	Kind string // direct or relay
	// RTT is the last measured round trip to the peer, MinRTT the lowest measured on the path.
	RTT, MinRTT time.Duration
	// The QUIC connection the path travels in (to the relay, on a relayed path), when HasCarrier.
	HasCarrier                         bool
	CwndBytes, InflightBytes, QuicLost uint64
	CarrierRTT                         time.Duration
	// Queue and QueuePeak are the path's datagram send queue, now and the most since the last read;
	// DropFull and DropAged what it dropped for lack of room and for waiting too long.
	Queue, QueuePeak   int
	DropFull, DropAged uint64
	DropRecv           uint64 // datagrams the path's own receive queue had no room for
	Carrier            string // noise3, reality2-quic, reality2-tcp or ws2; "": not known
}

// PathTeller is implemented by a transport that knows its paths.
type PathTeller interface {
	PathInfo(peer types.PeerID) (PathInfo, bool)
	// ActivePath is which path it is, without taking the queue's peak.
	ActivePath(peer types.PeerID) (id uint64, kind string, ok bool)
}

// PathTimer is implemented by a transport that can tell the round trip to a peer without touching
// what PathTeller counts.
type PathTimer interface {
	PathRTT(peer types.PeerID) (time.Duration, bool)
}

// PortGauge is implemented by a transport that knows the queue the node's call media waits in
// before it reaches the call: how many wait now, and the most since the last call.
type PortGauge interface {
	PortQueue() (now, peak int)
}

// ClockCorrector is implemented by a transport whose times are corrected: by how much the clock
// it stamps with is ahead of the local one. Two logs of one call are laid over each other with it.
type ClockCorrector interface {
	ClockCorrection() time.Duration
}

// BurstMeter is implemented by a transport that measures how bursty the media it sends is: the
// most datagrams within 10 ms since the last call.
type BurstMeter interface {
	TakeBurstPeak() int
}

// DatagramFloor is implemented by a transport whose datagrams carry fewer bytes than the call
// layer's v1 budget (media.DatagramBudget, 1242). The v2 sessions work on the 1232-byte floor of
// every path (wire.md 2.4, callnet.MaxDatagram); media seals fragments to fit it, or the transport
// refuses them with ErrDatagramTooLarge and the media is lost.
type DatagramFloor interface {
	DatagramFloor() int
}

// ErrDatagramTooLarge reports that an unreliable frame did not fit into one datagram; the sender
// may put it on the reliable path instead.
var ErrDatagramTooLarge = errors.New("call frame does not fit into a datagram")
