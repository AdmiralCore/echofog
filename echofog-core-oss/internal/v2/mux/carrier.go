// Package mux carries an EchoFog v2 session (docs/protocol/v2/wire.md §5.2, §6–§8): the native
// byte-stream mux that replaces smux (Decision D14), the session-level stream layer (OPEN,
// CLOSE, UNSUPPORTED delivery), the control stream (PING, PONG, GOAWAY, PATH_ABANDON), paths and
// PATH_BIND, sealed records and sealed mode, and datagrams.
//
// The package does not run the handshake. It consumes the result of one through the small Keys
// interface (session ID, role, session secret, final hash, transport keys), so it can be tested
// with fixed keys and wired to any handshake implementation.
package mux

import (
	"context"
	"io"
	"time"
)

// RawStream is one stream of a carrier: a QUIC stream, or a stream of the byte-stream mux.
type RawStream interface {
	io.Reader
	io.Writer
	// ID is the carrier's stream ID; 0 is the first stream of the carrier client.
	ID() uint64
	// CloseWrite ends the sending direction (FIN).
	CloseWrite() error
	// Close ends the sending direction and abandons the receiving one.
	Close() error
	// Reset aborts the stream in both directions with an application error code.
	Reset(code uint64)
	SetReadDeadline(t time.Time) error
	SetWriteDeadline(t time.Time) error
}

// Carrier is one carrier connection: QUIC (native streams and DATAGRAM frames) or a byte-stream
// carrier under the mux of this package (TCP suites, ws2, relay stream circuits).
type Carrier interface {
	OpenStream(ctx context.Context) (RawStream, error)
	AcceptStream(ctx context.Context) (RawStream, error)
	// SendDatagram sends one datagram (wire.md §6.5) best effort; a full queue drops it (counted, see
	// DatagramLossCounter). A datagram larger than MaxDatagramSize is refused with ErrDatagramTooLarge,
	// never accepted and lost.
	SendDatagram(d []byte) error
	// MaxDatagramSize is the largest datagram SendDatagram takes right now, at most MaxDatagram. It
	// comes from this side's own transport state (the smaller of the path and what the peer
	// advertises), so a peer can only lower it. It can fall while the carrier lives (path MTU).
	MaxDatagramSize() int
	ReceiveDatagram(ctx context.Context) ([]byte, error)
	// ChannelBinding is cb of the carrier's TLS session (handshake.md §3.2).
	ChannelBinding() [32]byte
	// Sealed reports that the carrier's TLS negotiated a classical group, so the path runs in
	// sealed mode (wire.md §8.5). Both sides know this from the negotiated group.
	Sealed() bool
	// IsClient reports whether this side opened the carrier (its streams have even IDs).
	IsClient() bool
	// LastReceive is the time the carrier last received authenticated bytes.
	LastReceive() time.Time
	Close() error
	Done() <-chan struct{}
}

// DatagramLoss counts the datagrams a carrier lost inside itself: its send queue was full, the
// transport refused them, or they were larger than the carrier could carry.
type DatagramLoss struct {
	QueueFull uint64 // the carrier's send queue was full
	TooLarge  uint64 // refused: larger than MaxDatagramSize (at the call or inside the transport)
	Failed    uint64 // the transport returned another error
	RecvFull  uint64 // a datagram arrived and the carrier's receive queue was full
}

// Total is every datagram lost inside the carrier.
func (l DatagramLoss) Total() uint64 { return l.QueueFull + l.TooLarge + l.Failed + l.RecvFull }

// LossOf is what c lost inside itself, 0 when it does not count. A carrier that wraps another
// forwards it: DatagramLoss() mux.DatagramLoss { return mux.LossOf(c.Carrier) }.
func LossOf(c Carrier) DatagramLoss {
	if lc, ok := c.(DatagramLossCounter); ok {
		return lc.DatagramLoss()
	}
	return DatagramLoss{}
}

// MediaOfferer is implemented by a carrier whose congestion control takes the local call-media rate
// into account (optional). The session reports the bytes of each call-media datagram (audio, video) it
// is about to send; forwarded and exit datagrams are not reported, so the rate is what this side
// itself offers. The one exception is relay/2: the media of a relayed call travels in the stream of
// its circuit, so the caller's circuit passes it to the stream's carrier, and the relay reports the
// bytes it forwards on a circuit to the carrier toward the other end (it cannot tell media from
// other sealed bytes; its rate limit per sender and the carrier's own ceiling bound the floor).
// A carrier that wraps another forwards it: OfferMedia(n int) { mux.OfferMedia(c.Carrier, n) }.
type MediaOfferer interface {
	OfferMedia(n int)
}

// OfferMedia reports n bytes of local call media sent on c, when c counts them.
func OfferMedia(c Carrier, n int) {
	if m, ok := c.(MediaOfferer); ok {
		m.OfferMedia(n)
	}
}

// DatagramLossCounter is implemented by a carrier that counts what it lost (optional).
type DatagramLossCounter interface {
	DatagramLoss() DatagramLoss
}
