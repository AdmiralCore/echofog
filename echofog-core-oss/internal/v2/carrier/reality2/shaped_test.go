package reality2

import (
	"bytes"
	"math"
	"net"
	"sort"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/frame"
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
				writes = append(writes, frame.AppendFrame(nil, frame.Frame{Type: frame.TypeMuxStream, Payload: make([]byte, 8+k*70)}))
			}
			l, _ := recordLens(t, client, writes)
			all = append(all, l...)
		}
		if d := ksDistance(all, ref); d > 0.15 {
			t.Fatalf("client=%v: %.3f away from the browser table, want at most 0.15", client, d)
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
			total++
			if tab[f.OuterRecordLen(len(b)+22)] { // the inner record: header 5, type 1, tag 16 around the plaintext
				hit++
			}
		}
	}
	if total == 0 || float64(hit)/float64(total) < 0.7 {
		t.Fatalf("%d of %d records have an outer length from the table", hit, total)
	}
}
