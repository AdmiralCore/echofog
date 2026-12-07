package mux

import (
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

// A peer that grants all the credit there is and then reads nothing from the carrier.
func TestAPeerThatDoesNotReadHoldsABoundedQueueAndIsClosed(t *testing.T) {
	a, b := net.Pipe()
	c := NewConn(a, ConnConfig{Client: true, WriteQueue: 256 << 10, StreamWriteQueue: 128 << 10, SlowReader: 500 * time.Millisecond})
	t.Cleanup(func() { c.Close(); b.Close() })
	st, err := c.OpenStream(ctxT(t))
	if err != nil {
		t.Fatal(err)
	}
	// the peer reads nothing, not even the announcement; its credit grants are still heard
	var grants []byte
	grants = frame.AppendFrame(grants, frame.Frame{Type: frame.TypeMuxWindow,
		Payload: frame.MuxWindow{StreamID: st.ID(), Increment: 1 << 40}.Append(nil)})
	grants = frame.AppendFrame(grants, frame.Frame{Type: frame.TypeMuxMaxData, Payload: frame.AppendVarint(nil, 1<<40)})
	if _, err := b.Write(grants); err != nil {
		t.Fatal(err)
	}
	var taken atomic.Int64
	wrote := make(chan error, 1)
	go func() {
		chunk := make([]byte, 16<<10)
		for taken.Load() < 32<<20 {
			n, err := st.Write(chunk)
			taken.Add(int64(n))
			if err != nil {
				wrote <- err
				return
			}
		}
		wrote <- nil
	}()
	select {
	case <-c.Done():
	case <-time.After(5 * time.Second):
		t.Fatalf("a connection nobody reads is still open, %d bytes taken", taken.Load())
	}
	if !errors.Is(c.Err(), ErrSlowReader) {
		t.Fatalf("closed with %v, want slow-reader", c.Err())
	}
	if err := <-wrote; err == nil {
		t.Fatalf("the writer was never held: %d bytes taken", taken.Load())
	}
	// the queue, and the batch the writer holds
	if n := taken.Load(); n > 256<<10+2*writeBatch {
		t.Fatalf("%d bytes taken for a peer that reads nothing", n)
	}
}

// throttled reads at about rate bytes a second.
type throttled struct {
	net.Conn
	rate int
}

func (r throttled) Read(p []byte) (int, error) {
	if len(p) > 4096 {
		p = p[:4096]
	}
	n, err := r.Conn.Read(p)
	time.Sleep(time.Duration(n) * time.Second / time.Duration(r.rate))
	return n, err
}

func TestAnHonestSlowReaderIsNotClosed(t *testing.T) {
	a, b := net.Pipe()
	const stall = 3 * time.Second
	c := NewConn(a, ConnConfig{Client: true, SlowReader: stall})
	s := NewConn(throttled{b, 64 << 10}, ConnConfig{SlowReader: stall})
	t.Cleanup(func() { c.Close(); s.Close() })
	ctx := ctxT(t)
	st, err := c.OpenStream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const total = 320 << 10 // five seconds, longer than the stall limit
	go func() {
		_, _ = st.Write(make([]byte, total))
		_ = st.CloseWrite()
	}()
	rs, err := s.AcceptStream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(rs)
	if err != nil || len(got) != total {
		t.Fatalf("read %d of %d: %v (writer: %v)", len(got), total, err, c.Err())
	}
}

// A stream whose reader takes nothing ends; the session and its other streams go on.
func TestAStreamNobodyReadsIsClosedAndTheOthersGoOn(t *testing.T) {
	var reasons sync.Map
	pr := sessionPair(t, true, func(a, b *Config) {
		a.WriteStall = 400 * time.Millisecond
		a.OnStall = func(reason string) { reasons.Store(reason, true) }
	})
	ctx := ctxT(t)
	st, err := pr.a.OpenStream(ctx, 3, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pr.b.AcceptStream(ctx); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		for {
			if err := st.WriteFrame(0x40, 0, make([]byte, 60000)); err != nil {
				done <- err
				return
			}
		}
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrSlowReader) {
			t.Fatalf("ended with %v, want slow-reader", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the write to a stream nobody reads never ends")
	}
	if _, ok := reasons.Load("slow-reader"); !ok {
		t.Fatal("the reason was not told")
	}
	st2, err := pr.a.OpenStream(ctx, 3, 2)
	if err != nil {
		t.Fatal(err)
	}
	if err := st2.WriteFrame(0x40, 0, deliver(1, "hi")); err != nil {
		t.Fatal(err)
	}
	rs2, err := pr.b.AcceptStream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs2.ReadFrame(); err != nil {
		t.Fatal(err)
	}
}

func TestAHundredSilentStreamsAreClosed(t *testing.T) {
	pr := sessionPair(t, false, func(a, b *Config) { b.OpenTimeout = 400 * time.Millisecond })
	ctx := ctxT(t)
	for i := 0; i < 50; i++ { // no OPEN at all
		if _, err := pr.path0.ca.OpenStream(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 50; i++ { // OPEN and nothing after it
		if _, err := pr.a.OpenStream(ctx, 3, 2); err != nil {
			t.Fatal(err)
		}
	}
	// one that speaks stays
	live, err := pr.a.OpenStream(ctx, 3, 2)
	if err != nil {
		t.Fatal(err)
	}
	if err := live.WriteFrame(0x40, 0, deliver(1, "hi")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 51; i++ {
		rs, err := pr.b.AcceptStream(ctx)
		if err != nil {
			t.Fatal(err)
		}
		go func() { _, _ = rs.ReadFrame() }()
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, peer := pr.b.StreamCounts()
		if peer == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d streams of the peer are still open, want the one that spoke", peer)
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(600 * time.Millisecond)
	if _, peer := pr.b.StreamCounts(); peer != 1 {
		t.Fatalf("the stream that spoke was closed too (%d open)", peer)
	}
}

// A write that is slow but moves is not one that is stuck: the time counts from the last it got on.
func TestASlowWriteThatMovesIsNotClosed(t *testing.T) {
	pr := sessionPair(t, false, func(a, b *Config) { a.WriteStall = 2 * time.Second })
	ctx := ctxT(t)
	st, err := pr.a.OpenStream(ctx, 3, 2)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.WriteFrame(0x40, 0, deliver(1, "hi")); err != nil {
		t.Fatal(err)
	}
	rs, err := pr.b.AcceptStream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.ReadFrame(); err != nil {
		t.Fatal(err)
	}
	const total = 1 << 20 // one write, more than three times the stall limit
	wrote := make(chan error, 1)
	go func() {
		_, err := st.Detach().Write(make([]byte, total))
		wrote <- err
	}()
	in, buf := rs.Detach(), make([]byte, 16<<10)
	for got := 0; got < total; {
		n, err := in.Read(buf)
		if err != nil {
			t.Fatalf("read %d of %d: %v (writer: %v)", got, total, err, <-wrote)
		}
		got += n
		time.Sleep(time.Duration(n) * 100 * time.Millisecond / (16 << 10))
	}
	if err := <-wrote; err != nil {
		t.Fatal(err)
	}
}

// The same of the carrier: a large burst of datagrams leaves in one batch and takes its time.
func TestALargeBatchThatMovesDoesNotCloseTheConnection(t *testing.T) {
	a, b := net.Pipe()
	const stall = 2 * time.Second
	c := NewConn(a, ConnConfig{Client: true, SlowReader: stall})
	s := NewConn(throttled{b, 384 << 10}, ConnConfig{SlowReader: stall})
	t.Cleanup(func() { c.Close(); s.Close() })
	st, err := c.OpenStream(ctxT(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Write(make([]byte, 128<<10)); err != nil { // the writer is busy while the burst queues
		t.Fatal(err)
	}
	for i := 0; i < 1500; i++ { // some 2 MiB: five seconds at this rate
		if err := c.SendDatagram(make([]byte, 1400)); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-c.Done():
		t.Fatalf("closed while the peer was reading: %v", c.Err())
	case <-time.After(6 * time.Second):
	}
}

func TestAnIdleStreamIsClosedUnlessBusy(t *testing.T) {
	pr := sessionPair(t, false, nil)
	ctx := ctxT(t)
	st, err := pr.a.OpenStream(ctx, 3, 2)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.WriteFrame(0x40, 0, deliver(1, "hi")); err != nil {
		t.Fatal(err)
	}
	rs, err := pr.b.AcceptStream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.ReadFrame(); err != nil {
		t.Fatal(err)
	}
	var busy atomic.Bool
	busy.Store(true)
	const idle = 300 * time.Millisecond
	touch, stop := rs.CloseWhenIdle(idle, busy.Load)
	defer stop()
	open := func() int { _, peer := pr.b.StreamCounts(); return peer }
	time.Sleep(3 * idle)
	if open() != 1 {
		t.Fatal("closed while a request was being answered")
	}
	busy.Store(false)
	touch() // the request was answered
	for i := 0; i < 6; i++ {
		time.Sleep(idle / 3)
		touch()
	}
	if open() != 1 {
		t.Fatal("closed while requests came")
	}
	waitFor(t, func() bool { return open() == 0 })
}
