package reality2

import (
	"bytes"
	"context"
	"io"
	"math"
	"net"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/shape"
)

// SURV-6b: the padding writer of the TCP carriers cuts the first records like a browser's.

func recordLens(t *testing.T, client bool, writes [][]byte) (lens []float64, stream []byte) {
	t.Helper()
	prof, err := shape.Builtin(shape.IDDefaultTLS)
	if err != nil {
		t.Fatal(err)
	}
	sink := &sinkConn{}
	w := wrapPadFor(sink, false, prof, client)
	for _, b := range writes {
		if n, err := w.Write(b); err != nil || n != len(b) {
			t.Fatalf("write: %d %v", n, err)
		}
	}
	for _, b := range sink.writes {
		lens = append(lens, float64(len(b)+17))
		stream = append(stream, b...)
	}
	return lens, stream
}

// The mux makes whole frames; a window of them goes out in records of browser lengths, and the byte stream still
// parses as the same frames (the padding frames aside).
func TestShapedWriterKeepsTheFramesAndMovesTheRecordBoundaries(t *testing.T) {
	var writes [][]byte
	var want []frame.Frame
	for i := 0; i < 60; i++ {
		f := frame.Frame{Type: frame.TypeMuxStream, Payload: make([]byte, 8+i%40)}
		want = append(want, f)
		writes = append(writes, frame.AppendFrame(nil, f))
	}
	_, stream := recordLens(t, true, writes)
	rd := frame.NewReader(bytes.NewReader(stream), nil)
	var got []frame.Frame
	for {
		f, err := rd.ReadFrame()
		if err != nil {
			break
		}
		if f.Type != frame.TypePadding {
			got = append(got, f)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("%d frames came out of %d", len(got), len(want))
	}
	for i := range got {
		if got[i].Type != want[i].Type || len(got[i].Payload) != len(want[i].Payload) {
			t.Fatalf("frame %d changed", i)
		}
	}
}

func TestShapedWriterDoesNotRoundSmallRecordsUpToBuckets(t *testing.T) {
	var writes [][]byte
	for i := 0; i < 20; i++ { // inside the window
		writes = append(writes, frame.AppendFrame(nil, frame.Frame{Type: frame.TypeMuxStream, Payload: make([]byte, 8)}))
	}
	lens, _ := recordLens(t, true, writes)
	small := 0
	for _, l := range lens {
		if l < 120 {
			small++
		}
	}
	if float64(small)/float64(len(lens)) < 0.5 {
		t.Fatalf("%d of %d records are under 120 bytes: small writes are still rounded up", small, len(lens))
	}
}

func TestShapedWriterFollowsTheDirectionsTable(t *testing.T) {
	prof, _ := shape.Builtin(shape.IDDefaultTLS)
	if prof.Records == nil {
		t.Fatal("default-tls has no record tables")
	}
	for _, client := range []bool{true, false} {
		tab := prof.Records.Down
		if client {
			tab = prof.Records.Up
		}
		var ref []float64
		for _, v := range tab {
			ref = append(ref, float64(v))
		}
		var all []float64
		for i := 0; i < 300; i++ {
			var writes [][]byte
			for k := 0; k < 12; k++ {
				writes = append(writes, frame.AppendFrame(nil, frame.Frame{Type: frame.TypeMuxStream, Payload: make([]byte, 8+k*400)}))
			}
			l, _ := recordLens(t, client, writes)
			sum := 0.0 // what a border reads: the records of the first 16 KB
			for _, v := range l {
				if sum >= 16384 {
					break
				}
				all = append(all, v)
				sum += v
			}
		}
		if d := ksDistance(all, ref); d > 0.2 {
			t.Fatalf("client=%v: %.3f away from the browser table, want at most 0.2", client, d)
		}
	}
}

func TestShapedWriterPassesThroughAfterTheWindow(t *testing.T) {
	prof, _ := shape.Builtin(shape.IDDefaultTLS)
	sink := &sinkConn{}
	w := wrapPadFor(sink, false, prof, false)
	big := frame.AppendFrame(nil, frame.Frame{Type: frame.TypeMuxStream, Payload: make([]byte, 1000)})
	for i := 0; i < 80; i++ { // far over the window
		if _, err := w.Write(big); err != nil {
			t.Fatal(err)
		}
	}
	last := sink.writes[len(sink.writes)-1]
	if len(last) != len(big) {
		t.Fatalf("a write after the window is %d bytes, want %d", len(last), len(big))
	}
}

func ksDistance(a, b []float64) float64 {
	sort.Float64s(a)
	sort.Float64s(b)
	var i, j int
	var d float64
	for i < len(a) && j < len(b) {
		x := math.Min(a[i], b[j])
		for i < len(a) && a[i] <= x {
			i++
		}
		for j < len(b) && b[j] <= x {
			j++
		}
		d = math.Max(d, math.Abs(float64(i)/float64(len(a))-float64(j)/float64(len(b))))
	}
	return d
}

// fakeWS is a TLS side over a WebSocket message connection: the framing of the outer record is the message
// connection's to tell (ws2.conn.OuterRecordLen).
type fakeWS struct {
	*sinkConn
	client bool
}

func (f *fakeWS) NetConn() net.Conn { return f }
func (f *fakeWS) OuterRecordLen(payload int) int {
	hdr := 2
	if payload >= 126 {
		hdr = 4
	}
	if f.client {
		hdr += 4
	}
	return payload + hdr + 17
}

// On ws2 the carrier's TLS runs inside WebSocket messages: the border sees the outer record of the message of
// the inner record, so the draw is made on that length.
func TestShapedWriterCountsTheWS2Framing(t *testing.T) {
	prof, _ := shape.Builtin(shape.IDDefaultTLS)
	if prof.Records == nil {
		t.Fatal("default-tls has no record tables")
	}
	tab := map[int]bool{}
	for _, v := range prof.Records.Up {
		tab[int(v)] = true
	}
	hit, total := 0, 0
	for i := 0; i < 200; i++ {
		f := &fakeWS{sinkConn: &sinkConn{}, client: true}
		w := wrapPadFor(f, false, prof, true)
		for k := 0; k < 8; k++ {
			_, _ = w.Write(frame.AppendFrame(nil, frame.Frame{Type: frame.TypeMuxStream, Payload: make([]byte, 20+k)}))
		}
		for _, b := range f.writes {
			if f.OuterRecordLen(len(b)+22) < 60 { // under the framing's own floor a draw cannot be met
				continue
			}
			total++
			if tab[f.OuterRecordLen(len(b)+22)] { // the inner record: header 5, type 1, tag 16 around the plaintext
				hit++
			}
		}
	}
	if total == 0 || float64(hit)/float64(total) < 0.85 {
		t.Fatalf("%d of %d records have an outer length from the table", hit, total)
	}
}

// teeConn records what crosses the wire of the client: its writes go up, its reads came down.
type teeConn struct {
	net.Conn
	mu       sync.Mutex
	up, down []byte
}

func (c *teeConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	c.mu.Lock()
	c.up = append(c.up, p[:n]...)
	c.mu.Unlock()
	return n, err
}

func (c *teeConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.mu.Lock()
	c.down = append(c.down, p[:n]...)
	c.mu.Unlock()
	return n, err
}

// tlsRecords reads a recorded TLS byte stream as records and returns the lengths of the application data ones.
func tlsRecords(b []byte) (app []int) {
	for len(b) >= 5 {
		n := int(b[3])<<8 | int(b[4])
		if len(b) < 5+n {
			break
		}
		if b[0] == 23 {
			app = append(app, n)
		}
		b = b[5+n:]
	}
	return app
}

// A real reality2-tcp pair over loopback: the TLS records the wire carries, in both directions, are the
// browser's small ones, not buckets of 512 and more (the end-to-end check of SURV-6b).
func TestRealCarrierWritesBrowserSizedRecords(t *testing.T) {
	r := newTCPRig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var tee *teeConn
	srvc := make(chan mux.Carrier, 1)
	go func() {
		if s, err := r.ln.Accept(ctx); err == nil {
			srvc <- s
		}
	}()
	params, err := objects.Marshal(&pb.SuiteParams{Sni: "cover.example", Shape: &pb.ShapeProfile{Id: shape.IDDefaultTLS}})
	if err != nil {
		t.Fatal(err)
	}
	addr := &pb.Addr{Suite: r.addr.Suite, Host: r.addr.Host, Port: r.addr.Port, Mask: r.addr.Mask, Params: params}
	c, err := NewTCPDialer(TCPDialerConfig{}).Dial(ctx, carrier.DialRequest{
		Card: r.card, Addr: addr,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			raw, err := (&net.Dialer{}).DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			tee = &teeConn{Conn: raw}
			return tee, nil
		},
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	s := <-srvc
	defer s.Close()
	cs, err := c.OpenStream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		ss, err := s.AcceptStream(ctx)
		if err != nil {
			return
		}
		buf := make([]byte, 64)
		for {
			n, err := ss.Read(buf)
			if err != nil {
				return
			}
			_, _ = ss.Write(buf[:n])
		}
	}()
	msg := make([]byte, 40)
	reply := make([]byte, 40)
	for i := 0; i < 60; i++ {
		if _, err := cs.Write(msg); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(cs, reply); err != nil {
			t.Fatal(err)
		}
		time.Sleep(3 * time.Millisecond)
	}
	tee.mu.Lock()
	up, down := tlsRecords(tee.up), tlsRecords(tee.down)
	tee.mu.Unlock()
	prof, _ := shape.Builtin(shape.IDDefaultTLS)
	for name, recs := range map[string][]int{"up": up, "down": down} {
		if len(recs) < 10 {
			t.Fatalf("%s: %d application records", name, len(recs))
		}
		tab := prof.Records.Up
		if name == "down" {
			tab = prof.Records.Down
		}
		in := map[int]bool{}
		for _, v := range tab {
			in[int(v)] = true
		}
		recs = recs[min(len(recs), 4):] // the handshake's own encrypted records
		hit := 0
		for _, n := range recs {
			if in[n] {
				hit++
			}
		}
		if float64(hit)/float64(len(recs)) < 0.6 {
			t.Fatalf("%s: %d of %d records have a length of the table", name, hit, len(recs))
		}
	}
}

// A sealed path is not shaped here: its records carry their own padding (wire.md 8.5 and 9). The byte layer returns the
// connection itself, and a write goes out as it is.
func TestSealedPathIsNotShaped(t *testing.T) {
	prof, _ := shape.Builtin(shape.IDDefaultTLS)
	for _, client := range []bool{true, false} {
		sink := &sinkConn{}
		w := wrapPadFor(sink, true, prof, client)
		if _, ok := any(w).(*padConn); ok {
			t.Fatalf("client=%v: a sealed path got a padding writer", client)
		}
		msg := frame.AppendFrame(nil, frame.Frame{Type: frame.TypeMuxStream, Payload: make([]byte, 300)})
		for i := 0; i < 5; i++ {
			if _, err := w.Write(msg); err != nil {
				t.Fatal(err)
			}
		}
		for _, b := range sink.writes {
			if len(b) != len(msg) {
				t.Fatalf("client=%v: a sealed write of %d bytes went out as %d", client, len(msg), len(b))
			}
		}
	}
}
