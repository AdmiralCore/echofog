package mux

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

// Defaults of the byte-stream mux (wire.md §5.2, §10).
const (
	DefaultStreamWindow = 256 << 10 // per stream
	DefaultConnWindow   = 4 << 20   // per connection
	DefaultMaxStreams   = 256       // open streams per side
	// DefaultDatagramQueue is the number of datagrams a queue holds: a key frame of a 4K stream is
	// several hundred datagrams within milliseconds (F7). DefaultDatagramQueueBytes bounds the bytes
	// of one receive queue, so a session costs at most that much however the queue is filled.
	DefaultDatagramQueue      = 2048
	DefaultDatagramQueueBytes = 3 << 20
	MaxDatagram               = 1452 // MUX_DATAGRAM payload maximum (registries.md §1)
)

// Limits against a peer that reads slowly or not at all (wire.md §10). The windows of flow control
// are granted by the peer, so they do not bound what this side holds; these do.
const (
	DefaultWriteQueue       = 4 << 20 // bytes of a connection waiting to be written
	DefaultStreamWriteQueue = 1 << 20 // of them, bytes of one stream
	// DefaultSlowReader is how long a write may go without getting on before what it writes to is closed.
	DefaultSlowReader = 2 * time.Minute
	// DefaultOpenTimeout is how long a stream the peer opened may say nothing.
	DefaultOpenTimeout = 30 * time.Second
)

// ErrSlowReader ends a connection or a stream whose peer took nothing for too long.
var ErrSlowReader = errors.New("mux: slow-reader")

// DefaultStreamIdle is how long a stream of requests may carry none.
const DefaultStreamIdle = 5 * time.Minute

// ErrSilent ends a stream on which the peer says nothing.
var ErrSilent = errors.New("mux: silent stream")

var (
	ErrConnClosed       = errors.New("mux: connection closed")
	ErrTooManyStreams   = errors.New("mux: too many open streams")
	ErrDatagramTooLarge = errors.New("mux: datagram too large")
	ErrWriteClosed      = errors.New("mux: write on closed stream")
	ErrDeadline         = deadlineError{}
	errFlowControl      = errors.New("mux: data beyond flow-control window")
	errUnknownLocalStrm = errors.New("mux: frame for a local stream that was never opened")
	errDataAfterFin     = errors.New("mux: data after FIN")
	errWrongLevel       = errors.New("mux: frame type not valid at connection level")
	errUnknownConnFrame = errors.New("mux: unknown connection-level frame without IGNORABLE")
	errMalformedConnFrm = errors.New("mux: malformed connection-level frame")
)

type deadlineError struct{}

func (deadlineError) Error() string   { return "mux: deadline exceeded" }
func (deadlineError) Timeout() bool   { return true }
func (deadlineError) Temporary() bool { return true }

// ViolationError closes the connection: the peer broke a rule of the mux. Abuse is true only for
// malformed or misused frames of known types (versioning.md §2 rule 2).
type ViolationError struct {
	Err   error
	Abuse bool
}

func (e *ViolationError) Error() string { return "mux: protocol violation: " + e.Err.Error() }
func (e *ViolationError) Unwrap() error { return e.Err }

// ResetError is returned by a stream that was reset.
type ResetError struct {
	Code   uint64
	Remote bool
}

func (e *ResetError) Error() string {
	side := "locally"
	if e.Remote {
		side = "by peer"
	}
	return fmt.Sprintf("mux: stream reset %s, code %d", side, e.Code)
}

// ConnConfig configures a byte-stream mux connection.
type ConnConfig struct {
	// Client: this side opened the carrier; its stream IDs are even (0, 2, 4, …).
	Client bool
	// ChannelBinding of the carrier's TLS session; Sealed if it negotiated a classical group.
	ChannelBinding [32]byte
	Sealed         bool
	StreamWindow   uint64
	ConnWindow     uint64
	MaxStreams     int
	DatagramQueue  int
	// DatagramQueueBytes bounds the bytes of the receive queue (0 = DefaultDatagramQueueBytes).
	DatagramQueueBytes int
	// WriteQueue and StreamWriteQueue bound the bytes waiting to be written (0 = the defaults);
	// SlowReader closes a connection that takes nothing for this long (0 = DefaultSlowReader).
	WriteQueue       int
	StreamWriteQueue int
	SlowReader       time.Duration
	// DatagramMaxAge, when set, drops a datagram that waited longer than this to be written.
	DatagramMaxAge time.Duration
	// OnViolation, if set, is called once when the peer breaks a mux rule.
	OnViolation func(*ViolationError)
	// Remote is the address of the peer's end of the transport, if the transport knows it.
	Remote net.Addr
}

// RemoteAddr is the address of the peer's end of the transport; nil when it is not known.
func (c *Conn) RemoteAddr() net.Addr { return c.cfg.Remote }

func (c *ConnConfig) fill() {
	if c.StreamWindow == 0 {
		c.StreamWindow = DefaultStreamWindow
	}
	if c.ConnWindow == 0 {
		c.ConnWindow = DefaultConnWindow
	}
	if c.MaxStreams == 0 {
		c.MaxStreams = DefaultMaxStreams
	}
	if c.DatagramQueue == 0 {
		c.DatagramQueue = DefaultDatagramQueue
	}
	if c.DatagramQueueBytes == 0 {
		c.DatagramQueueBytes = DefaultDatagramQueueBytes
	}
	if c.WriteQueue == 0 {
		c.WriteQueue = DefaultWriteQueue
	}
	if c.StreamWriteQueue == 0 {
		c.StreamWriteQueue = DefaultStreamWriteQueue
	}
	if c.SlowReader == 0 {
		c.SlowReader = DefaultSlowReader
	}
}

// ConnStats counts what the connection dropped or skipped.
type ConnStats struct {
	DatagramsDroppedOut   uint64 // send queue full
	DatagramsAged         uint64 // waited longer than DatagramMaxAge for the writer
	DatagramsDroppedIn    uint64 // receive queue full
	DatagramsDroppedBytes uint64 // part of DatagramsDroppedIn cut by the byte ceiling
	StreamsRefused        uint64 // peer exceeded MaxStreams
	FramesSkipped         uint64 // unknown IGNORABLE frames
}

// Conn is the native byte-stream mux (wire.md §5.2, Decision D14) over one carrier byte stream
// (the TLS application data of reality2-tcp or ws2, or the plaintext of a relay stream
// circuit's sealed records). It implements Carrier.
//
// Writes go through one writer goroutine; the reader goroutine never blocks on the carrier's
// write side, so two peers that both write cannot deadlock.
type Conn struct {
	rw  io.ReadWriteCloser
	cfg ConnConfig

	mu      sync.Mutex
	cond    *sync.Cond
	streams map[uint64]*connStream
	// nextLocal is the next ID this side opens; peerNext is one past the highest peer ID seen
	// (in the peer's own numbering: id>>1).
	nextLocal  uint64
	peerNext   uint64
	localOpen  int
	peerOpen   int
	connCredit uint64 // send credit at connection level
	recvLimit  uint64 // connection-level receive limit (bytes)
	recvd      uint64
	consumed   uint64
	advertised uint64 // consumed at the last MUX_MAX_DATA
	ctrlQ      [][]byte
	dataQ      []queuedFrame
	queued     int // bytes in dataQ
	dgramQ     [][]byte
	dgramPeak  int // the most dgramQ held since DatagramQueue was asked
	// carrierName is what the connection travels in (SetCarrierName)
	carrierName atomic.Pointer[string]
	dgramAt     []time.Time // when each queued datagram came
	dgramCls    []Class     // the class of each queued datagram
	writing     bool
	// Sealed mode (wire.md §8.5): after StartSealing, the carrier is one pipe of records.
	// plainBacklog holds what was queued before the switch; it leaves in plaintext first.
	rec          *RecordConn
	plainBacklog []byte
	err          error
	stats        ConnStats

	acceptQ  []*connStream
	acceptCh chan struct{}
	dgramIn  chan []byte
	// dgramInBytes is the payload bytes in dgramIn: the queue is bounded by count and by bytes.
	dgramInBytes atomic.Int64
	wake         chan struct{}
	done         chan struct{}
	lastRecv     atomic.Int64
}

// queuedFrame is one frame of dataQ; s is the stream whose data it is, if its bytes count for one.
type queuedFrame struct {
	b []byte
	s *connStream
}

// NewConn starts a mux connection on rw.
func NewConn(rw io.ReadWriteCloser, cfg ConnConfig) *Conn {
	cfg.fill()
	c := &Conn{
		rw:         rw,
		cfg:        cfg,
		streams:    make(map[uint64]*connStream),
		connCredit: cfg.ConnWindow,
		recvLimit:  cfg.ConnWindow,
		acceptCh:   make(chan struct{}, 1),
		dgramIn:    make(chan []byte, cfg.DatagramQueue),
		wake:       make(chan struct{}, 1),
		done:       make(chan struct{}),
	}
	if !cfg.Client {
		c.nextLocal = 1
	}
	c.cond = sync.NewCond(&c.mu)
	c.lastRecv.Store(time.Now().UnixNano())
	go c.readLoop()
	go c.writeLoop()
	return c
}

func (c *Conn) ChannelBinding() [32]byte { return c.cfg.ChannelBinding }
func (c *Conn) Sealed() bool             { return c.cfg.Sealed }
func (c *Conn) IsClient() bool           { return c.cfg.Client }
func (c *Conn) Done() <-chan struct{}    { return c.done }
func (c *Conn) LastReceive() time.Time   { return time.Unix(0, c.lastRecv.Load()) }

// Err returns the error that closed the connection, or nil.
func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Stats returns a snapshot of the counters.
func (c *Conn) Stats() ConnStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

// Close closes the connection and every stream.
func (c *Conn) Close() error {
	c.fail(ErrConnClosed)
	return nil
}

func (c *Conn) fail(err error) {
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return
	}
	c.err = err
	c.cond.Broadcast()
	c.mu.Unlock()
	// The violation hook runs before Done is closed, so observers of Done see its effects.
	var v *ViolationError
	if errors.As(err, &v) && c.cfg.OnViolation != nil {
		c.cfg.OnViolation(v)
	}
	close(c.done)
	c.rw.Close()
}

func (c *Conn) violation(err error, abuse bool) {
	c.fail(&ViolationError{Err: err, Abuse: abuse})
}

func (c *Conn) signal() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// isLocal reports whether a stream ID belongs to this side.
func (c *Conn) isLocal(id uint64) bool { return (id&1 == 0) == c.cfg.Client }

// OpenStream opens a new stream. It is announced to the peer by its first MUX_STREAM.
func (c *Conn) OpenStream(ctx context.Context) (RawStream, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return nil, c.err
	}
	if c.localOpen >= c.cfg.MaxStreams {
		return nil, ErrTooManyStreams
	}
	if c.nextLocal > frame.MaxVarint {
		return nil, ErrTooManyStreams
	}
	s := c.newStream(c.nextLocal)
	c.nextLocal += 2
	c.localOpen++
	// Announce the stream at once with an empty MUX_STREAM, so streams reach the peer in ID
	// order: a receiver treats a peer ID below the highest one it has seen as finished.
	s.announced = true
	c.queueData(frame.AppendFrame(nil, frame.Frame{Type: frame.TypeMuxStream,
		Payload: frame.MuxStream{StreamID: s.id}.Append(nil)}))
	return s, nil
}

// AcceptStream returns the next stream opened by the peer.
func (c *Conn) AcceptStream(ctx context.Context) (RawStream, error) {
	for {
		c.mu.Lock()
		for len(c.acceptQ) > 0 {
			s := c.acceptQ[0]
			c.acceptQ[0] = nil
			c.acceptQ = c.acceptQ[1:]
			if len(c.acceptQ) == 0 {
				c.acceptQ = nil
			}
			if !s.removed || len(s.buf) > 0 || s.recvFin {
				if len(c.acceptQ) > 0 {
					select {
					case c.acceptCh <- struct{}{}:
					default:
					}
				}
				c.mu.Unlock()
				return s, nil
			}
		}
		err := c.err
		c.mu.Unlock()
		if err != nil {
			return nil, err
		}
		select {
		case <-c.acceptCh:
		case <-c.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// DatagramMaxAge is ConnConfig.DatagramMaxAge of the connection.
func (c *Conn) DatagramMaxAge() time.Duration { return c.cfg.DatagramMaxAge }

// MaxDatagramSize is the largest datagram SendDatagram takes (Carrier).
func (c *Conn) MaxDatagramSize() int { return MaxDatagram }

// DatagramLoss is what the connection dropped at its datagram queues (DatagramLossCounter).
func (c *Conn) DatagramLoss() DatagramLoss {
	c.mu.Lock()
	defer c.mu.Unlock()
	return DatagramLoss{QueueFull: c.stats.DatagramsDroppedOut, RecvFull: c.stats.DatagramsDroppedIn, Aged: c.stats.DatagramsAged}
}

// SendDatagram queues one datagram in a MUX_DATAGRAM frame. A full queue drops it (counted).
func (c *Conn) SendDatagram(d []byte) error { return c.SendDatagramClass(d, ClassBase) }

// SendDatagramClass is SendDatagram with the class of the datagram: a full queue makes room for a more
// important one by dropping the oldest of the least important class it holds (counted), and writes
// the more important classes first (ClassQueue).
func (c *Conn) SendDatagramClass(d []byte, class Class) error {
	if len(d) > MaxDatagram {
		return ErrDatagramTooLarge
	}
	b := frame.AppendFrame(nil, frame.Frame{Type: frame.TypeMuxDatagram, Payload: d})
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return err
	}
	if len(c.dgramQ) >= c.cfg.DatagramQueue {
		// the oldest datagram of the least important class goes, if that class is below the new one's
		victim, worst := -1, class
		for i, k := range c.dgramCls {
			if k > worst {
				victim, worst = i, k
			}
		}
		c.stats.DatagramsDroppedOut++
		if victim < 0 {
			c.mu.Unlock()
			return nil
		}
		c.dgramQ = append(c.dgramQ[:victim], c.dgramQ[victim+1:]...)
		c.dgramAt = append(c.dgramAt[:victim], c.dgramAt[victim+1:]...)
		c.dgramCls = append(c.dgramCls[:victim], c.dgramCls[victim+1:]...)
	}
	c.dgramQ = append(c.dgramQ, b)
	c.dgramAt = append(c.dgramAt, time.Now())
	c.dgramCls = append(c.dgramCls, class)
	c.dgramPeak = max(c.dgramPeak, len(c.dgramQ))
	c.mu.Unlock()
	c.signal()
	return nil
}

// ReceiveDatagram returns the next received datagram.
func (c *Conn) ReceiveDatagram(ctx context.Context) ([]byte, error) {
	select {
	case d := <-c.dgramIn:
		c.dgramInBytes.Add(-int64(len(d)))
		return d, nil
	case <-c.done:
		return nil, c.Err()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// ---- writer

const writeBatch = 64 << 10

// A write is given out in steps, and the time a peer may take nothing counts anew at each: what
// is slow but moves is kept. The carrier step is above an ordinary batch, so those stay whole.
const (
	stallStep   = writeBatch
	carrierStep = 2 * writeBatch
)

// writeSteps writes b to w, restarting the stall timer at every step.
func writeSteps(w io.Writer, b []byte, stall *time.Timer, d time.Duration) error {
	defer stall.Stop()
	for len(b) > 0 {
		stall.Reset(d)
		n, err := w.Write(b[:min(carrierStep, len(b))])
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		b = b[n:]
	}
	return nil
}

// agedDatagramBatch bounds the datagrams of one write of a queue with a maximum age: the rest stays
// in the queue, where it can still be dropped, and stream data takes the other half of the write.
const agedDatagramBatch = writeBatch / 2

// takeDatagramsLocked appends the queued datagrams to buf. Without a maximum age it takes them all.
// With one it drops those that waited too long (DatagramsAged) and takes
// at most agedDatagramBatch bytes. Call with c.mu held.
func (c *Conn) takeDatagramsLocked(buf *[]byte) {
	maxAge := c.cfg.DatagramMaxAge
	now, size := time.Now(), 0
	gone := make([]bool, len(c.dgramQ)) // written, or dropped for age
	// the more important classes go first, each in the order it came
	for k := Class(0); k < numClasses; k++ {
		for i := range c.dgramQ {
			if c.dgramCls[i] != k || gone[i] {
				continue
			}
			if maxAge > 0 && now.Sub(c.dgramAt[i]) > maxAge {
				c.stats.DatagramsAged++
				gone[i] = true
				continue
			}
			if maxAge > 0 && size >= agedDatagramBatch {
				continue // stays in the queue, where it can still be dropped
			}
			*buf = append(*buf, c.dgramQ[i]...)
			size += len(c.dgramQ[i])
			gone[i] = true
		}
	}
	keep := 0
	for i := range c.dgramQ {
		if gone[i] {
			continue
		}
		c.dgramQ[keep], c.dgramAt[keep], c.dgramCls[keep] = c.dgramQ[i], c.dgramAt[i], c.dgramCls[i]
		keep++
	}
	clear(c.dgramQ[keep:])
	c.dgramQ, c.dgramAt, c.dgramCls = c.dgramQ[:keep], c.dgramAt[:keep], c.dgramCls[:keep]
}

func (c *Conn) writeLoop() {
	var buf []byte
	// a peer that takes no step of a write for this long reads too slowly to be kept
	stall := time.AfterFunc(c.cfg.SlowReader, func() { c.fail(fmt.Errorf("mux: carrier write: %w", ErrSlowReader)) })
	stall.Stop()
	defer stall.Stop()
	for {
		c.mu.Lock()
		for len(c.ctrlQ) == 0 && len(c.dataQ) == 0 && len(c.dgramQ) == 0 && len(c.plainBacklog) == 0 && c.err == nil {
			c.mu.Unlock()
			select {
			case <-c.wake:
			case <-c.done:
			}
			c.mu.Lock()
		}
		if c.err != nil {
			c.mu.Unlock()
			return
		}
		if len(c.plainBacklog) > 0 {
			b := c.plainBacklog
			c.plainBacklog = nil
			c.writing = true
			c.mu.Unlock()
			err := writeSteps(c.rw, b, stall, c.cfg.SlowReader)
			c.mu.Lock()
			c.writing = false
			c.cond.Broadcast()
			if err != nil {
				c.mu.Unlock()
				c.fail(fmt.Errorf("mux: carrier write: %w", err))
				return
			}
		}
		rec := c.rec
		buf = buf[:0]
		// Window updates first: they unblock the peer. Then datagrams (latency), then data in
		// FIFO order (data, FIN and MUX_RESET of a stream stay in order).
		for _, b := range c.ctrlQ {
			buf = append(buf, b...)
		}
		c.ctrlQ = c.ctrlQ[:0]
		c.takeDatagramsLocked(&buf)
		// Where buf turns from letters to the rest and back: in sealed mode each run has records of its own,
		// so that letters are padded and nothing else is.
		var turns []int
		letters := false
		n := 0
		for n < len(c.dataQ) && len(buf) < writeBatch {
			f := c.dataQ[n]
			if f.s != nil && f.s.letters != letters {
				turns, letters = append(turns, len(buf)), f.s.letters
			}
			buf = append(buf, f.b...)
			c.queued -= len(f.b)
			if f.s != nil {
				f.s.queued -= len(f.b)
			}
			c.dataQ[n] = queuedFrame{}
			n++
		}
		c.dataQ = c.dataQ[n:]
		c.writing = true
		c.mu.Unlock()
		var err error
		if rec == nil {
			if len(buf) > 0 {
				err = writeSteps(c.rw, buf, stall, c.cfg.SlowReader)
			}
		} else {
			from := 0
			for i, to := range append(turns, len(buf)) {
				var w io.Writer = rec
				if i%2 == 1 { // the runs alternate, and the first one is not of letters
					w = letterWriter{rec}
				}
				if err == nil && to > from {
					err = writeSteps(w, buf[from:to], stall, c.cfg.SlowReader)
				}
				from = to
			}
		}
		c.mu.Lock()
		c.writing = false
		c.cond.Broadcast()
		c.mu.Unlock()
		if err != nil {
			c.fail(fmt.Errorf("mux: carrier write: %w", err))
			return
		}
	}
}

// StartSealing switches the carrier to sealed records (wire.md §8.4–§8.5): on a byte-stream
// carrier in sealed mode the records wrap the whole connection-level frame sequence, so the
// carrier is one pipe (pipe 0) of path pathID. Everything queued before the call still leaves in
// plaintext; everything after is sealed. Received bytes are records from the next frame on.
//
// Until then a sealed-mode Conn reads one frame at a time and only while stream 0 is waiting
// for bytes (or does not exist yet), so it never reads records of the peer as plain frames.
func (c *Conn) StartSealing(s *Sealer, pathID uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rec != nil {
		return
	}
	for _, q := range [][][]byte{c.ctrlQ, c.dgramQ} {
		for _, b := range q {
			c.plainBacklog = append(c.plainBacklog, b...)
		}
	}
	for _, f := range c.dataQ {
		c.plainBacklog = append(c.plainBacklog, f.b...)
		if f.s != nil {
			f.s.queued -= len(f.b)
		}
	}
	c.queued = 0
	c.ctrlQ, c.dgramQ, c.dataQ = c.ctrlQ[:0], c.dgramQ[:0], nil
	c.dgramAt, c.dgramCls = c.dgramAt[:0], c.dgramCls[:0]
	c.rec = &RecordConn{rw: c.rw, sealOut: s, sealIn: s, pathID: pathID}
	c.cond.Broadcast()
	c.signal()
}

// gateOpenLocked: before the switch, a sealed-mode reader may read the next frame only when
// stream 0 is blocked waiting for bytes, or, on the carrier server, before stream 0 exists (the
// client speaks first). The reader therefore never takes the peer's first records for frames.
func (c *Conn) gateOpenLocked() bool {
	if c.rec != nil || c.err != nil {
		return true
	}
	s0 := c.streams[0]
	if s0 == nil {
		return !c.cfg.Client && c.peerNext == 0
	}
	return s0.waiting > 0 && len(s0.buf) == 0
}

// switchReader reads plain carrier bytes before StartSealing and record plaintext after it.
type switchReader struct{ c *Conn }

func (r switchReader) Read(p []byte) (int, error) {
	r.c.mu.Lock()
	rec := r.c.rec
	r.c.mu.Unlock()
	if rec != nil {
		return rec.Read(p)
	}
	return r.c.rw.Read(p)
}

// CloseAfterFlush closes the connection once every queued frame was written to the carrier,
// or after timeout. It lets a last GOAWAY or CLOSE reach the peer.
func (c *Conn) CloseAfterFlush(timeout time.Duration) {
	t := time.AfterFunc(timeout, func() { c.Close() })
	defer t.Stop()
	c.mu.Lock()
	for c.err == nil && (c.writing || len(c.ctrlQ)+len(c.dataQ)+len(c.dgramQ)+len(c.plainBacklog) > 0) {
		c.cond.Wait()
	}
	c.mu.Unlock()
	c.Close()
}

func (c *Conn) queueCtrl(b []byte) {
	c.ctrlQ = append(c.ctrlQ, b)
	c.signal()
}

func (c *Conn) queueData(b []byte) { c.queueStream(nil, b) }

// queueStream queues a frame of dataQ. Stream data waits for room before it gets here; what does
// not (resets of refused streams, FINs) closes the connection if it piles up unread.
func (c *Conn) queueStream(s *connStream, b []byte) {
	c.dataQ = append(c.dataQ, queuedFrame{b, s})
	c.queued += len(b)
	if s != nil {
		s.queued += len(b)
	}
	if c.queued > 2*c.cfg.WriteQueue {
		go c.fail(fmt.Errorf("mux: write queue: %w", ErrSlowReader))
	}
	c.signal()
}

// ---- reader

func (c *Conn) readLoop() {
	rd := frame.NewReader(switchReader{c}, nil)
	for {
		if c.cfg.Sealed {
			c.mu.Lock()
			for !c.gateOpenLocked() {
				c.cond.Wait()
			}
			c.mu.Unlock()
		}
		f, err := rd.ReadFrame()
		if sk := rd.Skipped(); sk > 0 {
			c.mu.Lock()
			c.stats.FramesSkipped = sk
			c.mu.Unlock()
		}
		if err != nil {
			switch {
			case frame.IsUnknown(err):
				// No stream to CLOSE at connection level: the carrier is closed. Not abuse.
				c.violation(errUnknownConnFrame, false)
			case frame.IsTooLarge(err):
				var tl *frame.TooLargeError
				errors.As(err, &tl)
				c.violation(err, tl.Known)
			case err == frame.ErrNonMinimal:
				c.violation(err, false)
			case err == io.EOF:
				c.fail(io.EOF)
			default:
				c.fail(fmt.Errorf("mux: carrier read: %w", err))
			}
			return
		}
		c.lastRecv.Store(time.Now().UnixNano())
		if err := c.handle(f); err != nil {
			return
		}
	}
}

func (c *Conn) handle(f frame.Frame) error {
	switch f.Type {
	case frame.TypePadding:
		return nil
	case frame.TypeMuxStream:
		m, err := frame.ParseMuxStream(f.Payload)
		if err != nil {
			c.violation(err, true)
			return err
		}
		return c.handleData(m)
	case frame.TypeMuxReset:
		m, err := frame.ParseMuxReset(f.Payload)
		if err != nil {
			c.violation(err, true)
			return err
		}
		return c.handleReset(m)
	case frame.TypeMuxWindow:
		m, err := frame.ParseMuxWindow(f.Payload)
		if err != nil {
			c.violation(err, true)
			return err
		}
		c.mu.Lock()
		if s := c.streams[m.StreamID]; s != nil {
			s.credit = addCap(s.credit, m.Increment)
			c.cond.Broadcast()
		} else if c.isLocal(m.StreamID) && m.StreamID >= c.nextLocal {
			c.mu.Unlock()
			c.violation(errUnknownLocalStrm, true)
			return errUnknownLocalStrm
		}
		c.mu.Unlock()
		return nil
	case frame.TypeMuxMaxData:
		inc, err := frame.ParseMuxMaxData(f.Payload)
		if err != nil {
			c.violation(err, true)
			return err
		}
		c.mu.Lock()
		c.connCredit = addCap(c.connCredit, inc)
		c.cond.Broadcast()
		c.mu.Unlock()
		return nil
	case frame.TypeMuxDatagram:
		n := int64(len(f.Payload))
		if c.dgramInBytes.Add(n) > int64(c.cfg.DatagramQueueBytes) {
			c.dgramInBytes.Add(-n)
			c.mu.Lock()
			c.stats.DatagramsDroppedIn++
			c.stats.DatagramsDroppedBytes++
			c.mu.Unlock()
			return nil
		}
		select {
		case c.dgramIn <- f.Payload:
		default:
			c.dgramInBytes.Add(-n)
			c.mu.Lock()
			c.stats.DatagramsDroppedIn++
			c.mu.Unlock()
		}
		return nil
	}
	// A known session-level type that is not valid at connection level.
	c.violation(fmt.Errorf("%w: %s", errWrongLevel, frame.TypeName(f.Type)), true)
	return errWrongLevel
}

func addCap(a, b uint64) uint64 {
	if a+b < a || a+b > frame.MaxVarint {
		return frame.MaxVarint
	}
	return a + b
}

func (c *Conn) handleData(m frame.MuxStream) error {
	n := uint64(len(m.Data))
	c.mu.Lock()
	if c.recvd+n > c.recvLimit {
		c.mu.Unlock()
		c.violation(errFlowControl, true)
		return errFlowControl
	}
	c.recvd += n
	s := c.streams[m.StreamID]
	if s == nil {
		var err error
		s, err = c.peerStreamLocked(m.StreamID)
		if err != nil {
			c.mu.Unlock()
			c.violation(err, true)
			return err
		}
		if s == nil { // closed, refused or reset: discard and return the connection credit
			c.consumeLocked(n)
			c.mu.Unlock()
			return nil
		}
	}
	if s.recvFin {
		c.mu.Unlock()
		c.violation(errDataAfterFin, true)
		return errDataAfterFin
	}
	if s.recvd+n > s.recvLimit {
		c.mu.Unlock()
		c.violation(errFlowControl, true)
		return errFlowControl
	}
	s.recvd += n
	if s.readAbandoned {
		c.consumeLocked(n)
	} else {
		s.buf = append(s.buf, m.Data...)
	}
	if m.Fin() {
		s.recvFin = true
		c.maybeRemoveLocked(s)
	}
	c.cond.Broadcast()
	c.mu.Unlock()
	return nil
}

// peerStreamLocked finds or creates the stream for an incoming frame with an ID not in the map.
// It returns nil, nil for a stream that is gone (or refused).
func (c *Conn) peerStreamLocked(id uint64) (*connStream, error) {
	if c.isLocal(id) {
		if id >= c.nextLocal {
			return nil, errUnknownLocalStrm
		}
		return nil, nil // a local stream that has finished
	}
	seq := id >> 1
	if seq < c.peerNext {
		return nil, nil // finished, reset or refused
	}
	c.peerNext = seq + 1
	if c.peerOpen >= c.cfg.MaxStreams {
		c.stats.StreamsRefused++
		c.queueData(frame.AppendFrame(nil, frame.Frame{Type: frame.TypeMuxReset,
			Payload: frame.MuxReset{StreamID: id, Code: frame.CodeRefused}.Append(nil)}))
		return nil, nil
	}
	s := c.newStream(id)
	c.peerOpen++
	if len(c.acceptQ) >= 4*c.cfg.MaxStreams { // drop entries for streams already gone
		q := c.acceptQ[:0]
		for _, e := range c.acceptQ {
			if !e.removed {
				q = append(q, e)
			}
		}
		c.acceptQ = q
	}
	c.acceptQ = append(c.acceptQ, s)
	select {
	case c.acceptCh <- struct{}{}:
	default:
	}
	return s, nil
}

func (c *Conn) handleReset(m frame.MuxReset) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.streams[m.StreamID]
	if s == nil {
		if c.isLocal(m.StreamID) {
			if m.StreamID >= c.nextLocal {
				c.mu.Unlock()
				c.violation(errUnknownLocalStrm, true)
				c.mu.Lock()
				return errUnknownLocalStrm
			}
			return nil
		}
		// A peer stream reset before any data: it is opened and gone.
		if seq := m.StreamID >> 1; seq >= c.peerNext {
			c.peerNext = seq + 1
		}
		return nil
	}
	if s.reset == nil {
		// Data that arrived before the reset stays readable (so a CLOSE frame sent just before
		// the reset is delivered); then reads fail.
		s.reset = &ResetError{Code: m.Code, Remote: true}
		s.sendDone = true
	}
	c.removeLocked(s)
	c.cond.Broadcast()
	return nil
}

func (c *Conn) consumeLocked(n uint64) {
	c.consumed += n
	if c.consumed-c.advertised >= c.cfg.ConnWindow/2 && c.err == nil {
		inc := c.consumed - c.advertised
		c.advertised = c.consumed
		c.recvLimit += inc
		c.queueCtrl(frame.AppendFrame(nil, frame.Frame{Type: frame.TypeMuxMaxData,
			Payload: frame.AppendVarint(nil, inc)}))
	}
}

func (c *Conn) removeLocked(s *connStream) {
	if s.removed {
		return
	}
	s.removed = true
	delete(c.streams, s.id)
	if c.isLocal(s.id) {
		c.localOpen--
	} else {
		c.peerOpen--
	}
}

// maybeRemoveLocked removes a stream from the table when both directions are finished.
func (c *Conn) maybeRemoveLocked(s *connStream) {
	if s.sendDone && (s.recvFin || s.readAbandoned) {
		c.removeLocked(s)
	}
}

// ---- streams

type connStream struct {
	c  *Conn
	id uint64

	// guarded by c.mu
	letters       bool // its data are letters (carriesLetters)
	announced     bool
	credit        uint64 // send credit
	queued        int    // bytes of this stream in dataQ
	sendDone      bool   // FIN sent or reset
	recvLimit     uint64
	recvd         uint64
	consumed      uint64
	advertised    uint64
	buf           []byte
	recvFin       bool
	readAbandoned bool
	reset         *ResetError
	removed       bool
	waiting       int // readers blocked on an empty buffer (opens the sealed-mode gate)
	rdl, wdl      time.Time
	rTimer        *time.Timer
	wTimer        *time.Timer
}

func (c *Conn) newStream(id uint64) *connStream {
	s := &connStream{c: c, id: id, credit: c.cfg.StreamWindow, recvLimit: c.cfg.StreamWindow}
	c.streams[id] = s
	return s
}

func (s *connStream) ID() uint64 { return s.id }

func expired(t time.Time) bool { return !t.IsZero() && !time.Now().Before(t) }

func (s *connStream) Read(p []byte) (int, error) {
	c := s.c
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(s.buf) == 0 && !s.recvFin && s.reset == nil && c.err == nil && !s.readAbandoned {
		if expired(s.rdl) {
			return 0, ErrDeadline
		}
		s.waiting++
		if s.waiting == 1 && c.cfg.Sealed && c.rec == nil {
			c.cond.Broadcast() // the sealed-mode reader gate may open
		}
		c.cond.Wait()
		s.waiting--
	}
	if len(s.buf) > 0 {
		n := copy(p, s.buf)
		s.buf = s.buf[n:]
		if len(s.buf) == 0 {
			s.buf = nil
		}
		s.consumed += uint64(n)
		if !s.recvFin && s.reset == nil && s.consumed-s.advertised >= c.cfg.StreamWindow/2 && c.err == nil {
			inc := s.consumed - s.advertised
			s.advertised = s.consumed
			s.recvLimit += inc
			c.queueCtrl(frame.AppendFrame(nil, frame.Frame{Type: frame.TypeMuxWindow,
				Payload: frame.MuxWindow{StreamID: s.id, Increment: inc}.Append(nil)}))
		}
		c.consumeLocked(uint64(n))
		return n, nil
	}
	switch {
	case s.reset != nil:
		return 0, s.reset
	case s.recvFin:
		return 0, io.EOF
	case s.readAbandoned:
		return 0, io.EOF
	}
	return 0, c.err
}

func (s *connStream) Write(p []byte) (int, error) {
	c := s.c
	written := 0
	for len(p) > 0 {
		c.mu.Lock()
		// the peer grants the credit; the room in the queue is ours
		for (s.credit == 0 || c.connCredit == 0 || c.queued >= c.cfg.WriteQueue || s.queued >= c.cfg.StreamWriteQueue) &&
			s.reset == nil && !s.sendDone && c.err == nil {
			if expired(s.wdl) {
				c.mu.Unlock()
				return written, ErrDeadline
			}
			c.cond.Wait()
		}
		switch {
		case s.reset != nil:
			c.mu.Unlock()
			return written, s.reset
		case s.sendDone:
			c.mu.Unlock()
			return written, ErrWriteClosed
		case c.err != nil:
			err := c.err
			c.mu.Unlock()
			return written, err
		}
		n := uint64(len(p))
		n = min(n, frame.MaxMuxData, s.credit, c.connCredit)
		s.credit -= n
		c.connCredit -= n
		s.announced = true
		c.queueStream(s, frame.AppendFrame(nil, frame.Frame{Type: frame.TypeMuxStream,
			Payload: frame.MuxStream{StreamID: s.id, Data: p[:n]}.Append(nil)}))
		c.mu.Unlock()
		p = p[n:]
		written += int(n)
	}
	return written, nil
}

// carriesLetters marks the data of the stream as letters: in sealed mode they leave in records of a class.
func (s *connStream) carriesLetters() {
	s.c.mu.Lock()
	defer s.c.mu.Unlock()
	s.letters = true
}

func (s *connStream) CloseWrite() error {
	c := s.c
	c.mu.Lock()
	defer c.mu.Unlock()
	if s.sendDone || s.reset != nil {
		return nil
	}
	if c.err != nil {
		return c.err
	}
	s.sendDone = true
	s.announced = true
	c.queueData(frame.AppendFrame(nil, frame.Frame{Type: frame.TypeMuxStream,
		Payload: frame.MuxStream{StreamID: s.id, Flags: frame.MuxFlagFin}.Append(nil)}))
	c.maybeRemoveLocked(s)
	c.cond.Broadcast()
	return nil
}

// Close sends FIN and abandons the receiving direction: buffered and later data is discarded
// and its connection credit returned.
func (s *connStream) Close() error {
	err := s.CloseWrite()
	c := s.c
	c.mu.Lock()
	if !s.readAbandoned {
		s.readAbandoned = true
		c.consumeLocked(uint64(len(s.buf)))
		s.buf = nil
		c.maybeRemoveLocked(s)
		c.cond.Broadcast()
	}
	c.mu.Unlock()
	return err
}

func (s *connStream) Reset(code uint64) {
	c := s.c
	c.mu.Lock()
	defer c.mu.Unlock()
	if s.reset != nil {
		return
	}
	s.reset = &ResetError{Code: code}
	if c.err == nil && !(s.sendDone && s.recvFin) {
		// In the data queue, after the stream's earlier frames (a CLOSE frame precedes it).
		c.queueData(frame.AppendFrame(nil, frame.Frame{Type: frame.TypeMuxReset,
			Payload: frame.MuxReset{StreamID: s.id, Code: code}.Append(nil)}))
	}
	s.sendDone = true
	c.consumeLocked(uint64(len(s.buf)))
	s.buf = nil
	s.readAbandoned = true
	c.removeLocked(s)
	c.cond.Broadcast()
}

func (s *connStream) setDeadline(t time.Time, dl *time.Time, tm **time.Timer) {
	c := s.c
	c.mu.Lock()
	defer c.mu.Unlock()
	*dl = t
	if *tm != nil {
		(*tm).Stop()
		*tm = nil
	}
	if !t.IsZero() {
		*tm = time.AfterFunc(time.Until(t), func() {
			c.mu.Lock()
			c.cond.Broadcast()
			c.mu.Unlock()
		})
	}
	c.cond.Broadcast()
}

func (s *connStream) SetReadDeadline(t time.Time) error {
	s.setDeadline(t, &s.rdl, &s.rTimer)
	return nil
}

func (s *connStream) SetWriteDeadline(t time.Time) error {
	s.setDeadline(t, &s.wdl, &s.wTimer)
	return nil
}
