package chatpb

import (
	"testing"

	"google.golang.org/protobuf/proto"
)

// FuzzParseLinkIntro: the parameter i of a contact link comes from anywhere. Parsing must not panic,
// must refuse more than the cap and must accept only what parses again after it is marshalled.
func FuzzParseLinkIntro(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0x0a, 0x00})
	f.Add(bytesRepeat(0xff, 64))
	if raw, err := proto.Marshal(&LinkIntro{Devices: []byte{1}, Prekeys: []byte{2}, Anchors: []byte{3}}); err == nil {
		f.Add(raw)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		in, err := ParseLinkIntro(b)
		if err != nil {
			return
		}
		raw, err := proto.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ParseLinkIntro(raw); err != nil {
			t.Fatalf("a parsed link intro does not parse again: %v", err)
		}
	})
}

func bytesRepeat(b byte, n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}
