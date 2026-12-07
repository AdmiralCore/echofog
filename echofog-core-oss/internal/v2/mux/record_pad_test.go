package mux

import (
	"bytes"
	"io"
	"testing"
)

// A sealed record is as long as one of the classes of wire.md 8.4, whatever it carries.
func TestSealedRecordsHaveTheLengthOfAClass(t *testing.T) {
	ik, rk := randomKeys(t)
	snd, err := NewSealer(ik)
	if err != nil {
		t.Fatal(err)
	}
	rcv, err := NewSealer(rk)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		data    int
		records []int
	}{
		{1, []int{1248}}, {1219, []int{1248}}, {1220, []int{4320}}, {4291, []int{4320}}, {4292, []int{16450}},
		{16384, []int{16450}}, {20000, []int{16450, 4320}},
	} {
		var wire bytes.Buffer
		w := NewRecordConn(nopCloser{&wire})
		w.StartSealing(snd, 0, uint64(c.data))
		in := bytes.Repeat([]byte{0x5a}, c.data)
		if _, err := w.Write(in); err != nil {
			t.Fatal(err)
		}
		var lengths []int
		for rest := wire.Bytes(); len(rest) > 0; {
			n := 2 + int(rest[0])<<8 + int(rest[1])
			lengths, rest = append(lengths, n), rest[n:]
		}
		if len(lengths) != len(c.records) {
			t.Fatalf("%d bytes: records %v, want %v", c.data, lengths, c.records)
		}
		for i := range lengths {
			if lengths[i] != c.records[i] {
				t.Errorf("%d bytes: records %v, want %v", c.data, lengths, c.records)
				break
			}
		}
		r := NewRecordConn(nopCloser{&wire})
		r.StartSealing(rcv, 0, uint64(c.data))
		out := make([]byte, c.data)
		if _, err := io.ReadFull(r, out); err != nil || !bytes.Equal(out, in) {
			t.Fatalf("%d bytes do not come back: %v", c.data, err)
		}
	}
}
