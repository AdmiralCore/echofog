package quicx

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	quic "github.com/apernet/quic-go"

	"github.com/echofog/echofog-core/internal/congestion"
	"github.com/echofog/echofog-core/internal/v2/mux"
)

const (
	// ChannelBindingLabel is the TLS exporter label of handshake.md §3.2.
	ChannelBindingLabel = "EXPORTER-echofog/hs2/channel"
	// channelBindingLen is the exporter length of handshake.md §3.2.
	channelBindingLen = 32

	// datagramQueue is how many outgoing datagrams are buffered before new ones
	// are dropped. Carrier datagrams are best effort (mux.Carrier).
	datagramQueue = 64
)

// Application error codes used when the carrier closes a connection itself
// (registries.md §10.2).
const (
	codeNoError           quic.ApplicationErrorCode = 0
	codeProtocolViolation quic.ApplicationErrorCode = 1
	codeInternal          quic.ApplicationErrorCode = 10
)

// ErrClassicalGroup reports that a path that must use X25519MLKEM768 negotiated a classical
// group. The carrier has already closed the connection on both ends when it is returned.
var ErrClassicalGroup = errors.New("quicx: classical TLS group on a path that must be post-quantum")

// Wrap turns one established QUIC connection into a mux.Carrier. client reports which side
// opened the connection; it is true for the dialer and false for the acceptor.
//
// The carrier reports sealed mode from the negotiated TLS group (wire.md §8.5): a classical
// group means sealed, X25519MLKEM768 does not. This is the reality2-quic policy, where the
// group mirrors the cover; noise3 must not allow a classical group at all and uses
// WrapNoise3.
//
// Wrap is called after the QUIC handshake has completed. If the TLS exporter for the channel
// binding fails, the connection is closed and the carrier's operations return that error.
func Wrap(conn *quic.Conn, client bool) mux.Carrier {
	return wrap(conn, client, false)
}

// WrapNoise3 is Wrap with the noise3 policy (wire.md §5.1): the inner TLS must have negotiated
// X25519MLKEM768. A classical group is a protocol failure, so the connection is closed with
// CLOSE{protocol-violation} on both ends and every carrier operation returns
// ErrClassicalGroup.
func WrapNoise3(conn *quic.Conn, client bool) mux.Carrier {
	return wrap(conn, client, true)
}

func wrap(conn *quic.Conn, client, requirePostQuantum bool) *Carrier {
	c := &Carrier{conn: conn, client: client, postQuantum: requirePostQuantum}
	c.lastReceive.Store(time.Now().UnixNano())

	group := conn.ConnectionState().TLS.CurveID
	c.sealed = !isPostQuantum(group)
	if requirePostQuantum && c.sealed {
		_ = conn.CloseWithError(codeProtocolViolation, "classical TLS group")
		c.fail = ErrClassicalGroup
		return c
	}

	binding, err := conn.ExportKeyingMaterial(ChannelBindingLabel, nil, channelBindingLen)
	if err != nil {
		_ = conn.CloseWithError(codeInternal, "channel binding")
		c.fail = fmt.Errorf("quicx: channel binding: %w", err)
		return c
	}
	copy(c.binding[:], binding)

	// Media rides the DATAGRAM frames of this connection, and quic-go's default controller reads every
	// lost packet as congestion: at 2 % loss it holds a 12 Mbit/s stream near 600 kbit/s (STREAM-LOAD-1,
	// F2). BBR follows the measured rate and delay instead, and mediaFloor keeps the window from falling below what this side offers (a loss-driven detector also collapses on jitter). The "conservative" profile is the one that
	// leaves a foreign loss-based flow on the same line its share (the standard profile took 80 % of a
	// shared line from a Cubic flow in TestBulkStreamOnTheCarrierLeavesAForeignFlowItsShare). The rate
	// stays bounded by what the call layer offers and by the peer's flow-control windows, not by this
	// controller; the peer can only slow it (its acknowledgements cannot make us send what we do not have).
	if cc := congestion.Build(conn, congestion.Config{Mode: congestion.BBR, BBRProfile: "conservative"}); cc != nil {
		c.floor = newMediaFloor(cc, &c.offered)
		conn.SetCongestionControl(c.floor)
	}
	c.out = mux.NewClassQueue(datagramQueue, mux.MaxDatagramAge)
	c.outWake = make(chan struct{}, 1)
	go c.sendDatagrams()
	go c.refuseUniStreams()
	return c
}

// isPostQuantum reports whether group gives post-quantum confidentiality (wire.md §5.1,
// handshake.md §3.2). Every other group, including an unknown zero, is classical.
func isPostQuantum(group tls.CurveID) bool {
	return group == tls.X25519MLKEM768
}

// Carrier is one QUIC connection seen as a mux.Carrier: native streams, DATAGRAM frames, the
// TLS channel binding and sealed mode.
type Carrier struct {
	conn    *quic.Conn
	client  bool
	binding [32]byte
	sealed  bool

	postQuantum bool // made by WrapNoise3

	// fail is set once, before Wrap returns, when the connection cannot be used.
	fail error

	// out holds the datagrams waiting for the connection: audio first, then the base layer, then the
	// upper layers, none older than mux.MaxDatagramAge; outWake tells the sender there is one.
	out     *mux.ClassQueue
	outWake chan struct{}

	// offered is the datagram rate this side asks the carrier to send (see mediaFloor).
	offered offeredRate
	floor   *mediaFloor // nil: no controller of ours on the connection

	// limit is the largest datagram the transport takes (MaxDatagramSize), read from the connection
	// and refreshed at most once per limitTTL or when the transport refuses a datagram as too big.
	limit   atomic.Int64
	limitAt atomic.Int64 // Unix nanoseconds of the last refresh

	// what was lost inside the carrier (mux.DatagramLoss)
	lostTooLarge atomic.Uint64
	lostFailed   atomic.Uint64

	lastReceive atomic.Int64 // Unix nanoseconds, updated on every successful read

	closeOnce sync.Once
	closeErr  error
}

// NativeDatagrams says that datagrams travel as QUIC datagrams, not inside a stream.
func (c *Carrier) NativeDatagrams() bool { return true }

// RemoteAddr is the address the peer's packets come from: the real one on a carrier that took a
// connection from a socket, the virtual one of a noise3 flow. A relay counts its clients by it.
func (c *Carrier) RemoteAddr() net.Addr { return c.conn.RemoteAddr() }

var (
	_ mux.Carrier             = (*Carrier)(nil)
	_ mux.DatagramLossCounter = (*Carrier)(nil)
	_ mux.MediaOfferer        = (*Carrier)(nil)
	_ mux.CarrierStatser      = (*Carrier)(nil)
)

// limitTTL is how long a read of the transport's datagram limit stands: the path MTU can change.
const limitTTL = time.Second

// probePayload is larger than any datagram the transport can take, so offering it to the connection
// is always refused with DatagramTooLargeError, which names the current limit, and sends nothing.
var probePayload = make([]byte, 1<<16)

// refreshLimit reads the limit from the connection.
func (c *Carrier) refreshLimit() int {
	n := 0
	var tooLarge *quic.DatagramTooLargeError
	switch err := c.conn.SendDatagram(probePayload); {
	case errors.As(err, &tooLarge):
		n = int(max(0, min(tooLarge.MaxDatagramPayloadSize, mux.MaxDatagram)))
	case err == nil:
		n = mux.MaxDatagram // cannot happen: no transport takes 64 KiB
	}
	c.storeLimit(n)
	return n
}

func (c *Carrier) storeLimit(n int) {
	c.limit.Store(int64(n))
	c.limitAt.Store(time.Now().UnixNano())
}

// MaxDatagramSize is the largest datagram SendDatagram takes now (mux.Carrier): the smaller of what
// this side's path allows and what the peer advertised, at most mux.MaxDatagram. The peer can only
// lower it. 0 when datagrams are off.
func (c *Carrier) MaxDatagramSize() int {
	if c.fail != nil {
		return 0
	}
	if at := c.limitAt.Load(); at != 0 && time.Since(time.Unix(0, at)) < limitTTL {
		return int(c.limit.Load())
	}
	return c.refreshLimit()
}

// DatagramLoss counts what was lost inside the carrier (mux.DatagramLossCounter).
func (c *Carrier) DatagramLoss() mux.DatagramLoss {
	return mux.DatagramLoss{QueueFull: c.out.Full(), Aged: c.out.Aged(), TooLarge: c.lostTooLarge.Load(), Failed: c.lostFailed.Load()}
}

// CarrierName implements mux.CarrierNamer: this package carries two suites, told apart by whether
// the group must be post-quantum (noise3 does).
func (c *Carrier) CarrierName() string {
	if c.postQuantum {
		return "noise3"
	}
	return "reality2-quic"
}

// CarrierStats implements mux.CarrierStatser.
func (c *Carrier) CarrierStats() (mux.CarrierStats, bool) {
	if c.floor == nil {
		return mux.CarrierStats{}, false
	}
	return c.floor.snapshot(), true
}

// OfferMedia records n bytes of local call media about to be sent (mux.MediaOfferer): the rate the media
// floor holds. Only the session reports it, so forwarded traffic never raises it.
func (c *Carrier) OfferMedia(n int) { c.offered.add(n, time.Now()) }

func (c *Carrier) failure() error { return c.fail }

func (c *Carrier) OpenStream(ctx context.Context) (mux.RawStream, error) {
	if err := c.failure(); err != nil {
		return nil, err
	}
	s, err := c.conn.OpenStreamSync(ctx)
	if err != nil {
		return nil, err
	}
	return &stream{Stream: s, carrier: c}, nil
}

func (c *Carrier) AcceptStream(ctx context.Context) (mux.RawStream, error) {
	if err := c.failure(); err != nil {
		return nil, err
	}
	s, err := c.conn.AcceptStream(ctx)
	if err != nil {
		return nil, err
	}
	return &stream{Stream: s, carrier: c}, nil
}

// SendDatagram queues one datagram. It never blocks: when the queue is full or the connection
// is gone, the datagram is dropped (counted), as mux.Carrier requires. A datagram larger than
// MaxDatagramSize is refused with mux.ErrDatagramTooLarge, not accepted and lost.
func (c *Carrier) SendDatagram(d []byte) error { return c.SendDatagramClass(d, mux.ClassBase) }

// SendDatagramClass is SendDatagram with the class of the datagram (mux.ClassCarrier): it goes before
// the less important ones, and a full queue drops the oldest of the least important class for it.
func (c *Carrier) SendDatagramClass(d []byte, class mux.Class) error {
	if err := c.failure(); err != nil {
		return err
	}
	if len(d) > c.MaxDatagramSize() {
		return mux.ErrDatagramTooLarge
	}
	p := make([]byte, len(d))
	copy(p, d)
	if c.out.Put(p, class, time.Now()) {
		select {
		case c.outWake <- struct{}{}:
		default:
		}
	}
	return nil // best effort: what the queue drops it counts
}

func (c *Carrier) ReceiveDatagram(ctx context.Context) ([]byte, error) {
	if err := c.failure(); err != nil {
		return nil, err
	}
	d, err := c.conn.ReceiveDatagram(ctx)
	if err != nil {
		return nil, err
	}
	c.touch()
	return d, nil
}

func (c *Carrier) ChannelBinding() [32]byte { return c.binding }
func (c *Carrier) Sealed() bool             { return c.sealed }
func (c *Carrier) IsClient() bool           { return c.client }

func (c *Carrier) LastReceive() time.Time {
	return time.Unix(0, c.lastReceive.Load())
}

func (c *Carrier) Close() error {
	c.closeOnce.Do(func() {
		c.closeErr = c.conn.CloseWithError(codeNoError, "")
	})
	return c.closeErr
}

func (c *Carrier) Done() <-chan struct{} { return c.conn.Context().Done() }

func (c *Carrier) touch() { c.lastReceive.Store(time.Now().UnixNano()) }

// sendDatagrams drains the best-effort send queue. quic-go's own send queue can block once it
// is full, which is fine: the connection's close ends the loop because SendDatagram then
// returns an error.
func (c *Carrier) sendDatagrams() {
	for {
		if p, ok := c.out.Take(time.Now()); ok {
			c.sendOne(p)
			continue
		}
		select {
		case <-c.outWake:
		case <-c.conn.Context().Done():
			return
		}
	}
}

// sendOne hands one datagram to the connection and counts it when the connection does not take it:
// too large for the limit it has by now (the limit is read again), or any other refusal.
func (c *Carrier) sendOne(p []byte) {
	err := c.conn.SendDatagram(p)
	if err == nil {
		return
	}
	var tooLarge *quic.DatagramTooLargeError
	if errors.As(err, &tooLarge) {
		c.storeLimit(int(max(0, min(tooLarge.MaxDatagramPayloadSize, mux.MaxDatagram))))
		c.lostTooLarge.Add(1)
		return
	}
	select {
	case <-c.conn.Context().Done():
		return // the connection ended: nothing was lost that mattered
	default:
	}
	c.lostFailed.Add(1)
}

// refuseUniStreams enforces the mux.Carrier contract: v2 has no unidirectional streams. The
// noise3 config advertises none at all, but a Chrome-parroting reality2 client must advertise
// Chrome's 103 to keep its fingerprint. Anything a peer opens anyway is cancelled at once.
func (c *Carrier) refuseUniStreams() {
	for {
		s, err := c.conn.AcceptUniStream(c.conn.Context())
		if err != nil {
			return
		}
		s.CancelRead(quic.StreamErrorCode(codeProtocolViolation))
	}
}

// stream adapts one QUIC bidirectional stream to mux.RawStream.
type stream struct {
	*quic.Stream
	carrier *Carrier
}

var _ mux.RawStream = (*stream)(nil)

func (s *stream) ID() uint64 { return uint64(s.Stream.StreamID()) }

func (s *stream) Read(p []byte) (int, error) {
	n, err := s.Stream.Read(p)
	if n > 0 {
		s.carrier.touch()
	}
	return n, resetError(err)
}

func (s *stream) CloseWrite() error { return s.Stream.Close() }

// Close ends the sending direction and abandons the receiving one (mux.RawStream).
func (s *stream) Close() error {
	err := s.Stream.Close()
	s.Stream.CancelRead(quic.StreamErrorCode(codeNoError))
	return err
}

// Reset aborts both directions with the application error code, which the peer reads as a
// remote reset.
func (s *stream) Reset(code uint64) {
	streamCode := quic.StreamErrorCode(code)
	s.Stream.CancelWrite(streamCode)
	s.Stream.CancelRead(streamCode)
}

// resetError translates a QUIC stream error into the mux reset error that the byte-stream mux
// and carriertest expect.
func resetError(err error) error {
	if err == nil {
		return nil
	}
	var streamErr *quic.StreamError
	if errors.As(err, &streamErr) {
		return &mux.ResetError{Code: uint64(streamErr.ErrorCode), Remote: streamErr.Remote}
	}
	return err
}
