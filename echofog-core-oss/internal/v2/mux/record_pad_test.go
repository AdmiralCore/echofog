package mux

import (
	"bytes"
	"io"
	"slices"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

func recordLengths(wire []byte) []int {
	var out []int
	for len(wire) > 0 {
		n := 2 + int(wire[0])<<8 + int(wire[1])
		out, wire = append(out, n), wire[n:]
	}
	return out
}

// A sealed record that carries letters is as long as one of the classes of wire.md 8.4; any other record is
// only as long as what it carries.
func TestOnlyRecordsOfLettersHaveTheLengthOfAClass(t *testing.T) {
	ik, rk := randomKeys(t)
	snd, err := NewSealer(ik)
	if err != nil {
		t.Fatal(err)
	}
	rcv, err := NewSealer(rk)
	if err != nil {
		t.Fatal(err)
	}
	pipe := uint64(0)
	run := func(letters bool, data int, want []int) {
		pipe++
		var wire bytes.Buffer
		w := NewRecordConn(nopCloser{&wire})
		w.StartSealing(snd, 0, pipe)
		if letters {
			w.carriesLetters()
		}
		in := bytes.Repeat([]byte{0x5a}, data)
		if _, err := w.Write(in); err != nil {
			t.Fatal(err)
		}
		if got := recordLengths(wire.Bytes()); !slices.Equal(got, want) {
			t.Errorf("letters %v, %d bytes: records %v, want %v", letters, data, got, want)
		}
		r := NewRecordConn(nopCloser{&wire})
		r.StartSealing(rcv, 0, pipe)
		out := make([]byte, data)
		if _, err := io.ReadFull(r, out); err != nil || !bytes.Equal(out, in) {
			t.Fatalf("%d bytes do not come back: %v", data, err)
		}
	}
	for _, c := range []struct {
		data    int
		records []int
	}{
		{1, []int{1248}}, {1219, []int{1248}}, {1220, []int{4320}}, {4291, []int{4320}}, {4292, []int{16450}},
		{16384, []int{16450}}, {20000, []int{16450, 4320}},
	} {
		run(true, c.data, c.records)
	}
	for _, n := range []int{1, 160, 1219, 1220, 16384} {
		run(false, n, []int{n + 2 + recordOverhead})
	}
}

// A relayed session carries calls in the same records as letters: a voice or video frame grows by no more
// than 5 %, and so does any stream but chat and mailbox.
func TestMediaThroughASealedPathIsNotPadded(t *testing.T) {
	pr := sessionPair(t, true, nil)
	ctx := ctxT(t)
	pr.a.Ping(ctx)
	// what leaves for one write of n bytes on a new stream of a service
	stream := func(service uint64, n int) []int {
		st, err := pr.a.OpenStream(ctx, service, 2)
		if err != nil {
			t.Fatal(err)
		}
		pr.a.Ping(ctx)
		before := len(pr.path0.ta.Bytes())
		if err := st.WriteFrame(0x40, 0, bytes.Repeat([]byte{7}, n)); err != nil {
			t.Fatal(err)
		}
		pr.a.Ping(ctx)
		return recordLengths(pr.path0.ta.Bytes()[before:])
	}
	for _, service := range []uint64{3, 4} { // chat, mailbox
		if got := stream(service, 2000); !slices.Contains(got, 4320) {
			t.Errorf("service %d: a letter left in records %v, want one of 4320", service, got)
		}
	}
	for _, n := range []int{160, 1100, 3000} {
		for _, l := range stream(7, n) { // files
			if l > n*105/100+64 {
				t.Errorf("a frame of %d bytes of another service left in a record of %d", n, l)
			}
		}
	}
	for _, n := range []int{160, 1100} { // a voice frame, a video fragment
		before := len(pr.path0.ta.Bytes())
		if err := pr.a.SendDatagram(frame.DgramCallAudio, make([]byte, n)); err != nil {
			t.Fatal(err)
		}
		pr.a.Ping(ctx)
		for _, l := range recordLengths(pr.path0.ta.Bytes()[before:]) {
			if l > n*105/100+80 {
				t.Errorf("a media datagram of %d bytes left in a record of %d", n, l)
			}
		}
	}
}

// The side that took the stream pads its answers too: a receipt that came back bare would say what it is.
func TestTheSideThatTookALetterStreamPadsItsAnswers(t *testing.T) {
	pr := sessionPair(t, true, nil)
	ctx := ctxT(t)
	st, err := pr.a.OpenStream(ctx, 3, 2) // chat
	if err != nil {
		t.Fatal(err)
	}
	if err := st.WriteFrame(0x40, 0, deliver(1, "yes")); err != nil {
		t.Fatal(err)
	}
	taken, err := pr.b.AcceptStream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pr.b.Ping(ctx)
	before := len(pr.path0.tb.Bytes())
	if err := taken.WriteFrame(0x40, 0, bytes.Repeat([]byte{7}, 2000)); err != nil {
		t.Fatal(err)
	}
	pr.b.Ping(ctx)
	if got := recordLengths(pr.path0.tb.Bytes()[before:]); !slices.Contains(got, 4320) {
		t.Fatalf("the answer left in records %v, want one of 4320", got)
	}
}
