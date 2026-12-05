package videolayer

import (
	"testing"

	"github.com/pion/rtp"
)

func marked(t *testing.T, m Mark, others map[uint8][]byte) []byte {
	t.Helper()
	p := rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: 112, SequenceNumber: 7, Timestamp: 9000, SSRC: 1}, Payload: []byte{0x65, 1, 2, 3}}
	p.Header.Extension, p.Header.ExtensionProfile = true, profileOneByte
	for id, v := range others {
		if err := p.Header.SetExtension(id, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Header.SetExtension(ExtensionID, m.Data()); err != nil {
		t.Fatal(err)
	}
	b, err := p.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestMarkRoundTrip(t *testing.T) {
	want := Mark{TID: 2, Start: true, Discardable: true, Index: 0, Count: 3, L0: 65535, L1: 1}
	b := marked(t, want, nil)
	if n := len(b) - 12 - 4; n != ExtensionLen {
		t.Fatalf("the mark adds %d bytes, ExtensionLen says %d", n, ExtensionLen)
	}
	got, off, ok := Find(b)
	if !ok || got != want {
		t.Fatalf("Find = %+v %v, want %+v", got, ok, want)
	}
	SetCounts(b, off, 10, 20)
	got, _, _ = Find(b)
	if got.L0 != 10 || got.L1 != 20 || got.TID != 2 || got.Count != 3 {
		t.Fatalf("after SetCounts: %+v", got)
	}
	var p rtp.Packet
	if err := p.Unmarshal(b); err != nil || len(p.Payload) != 4 || p.Payload[0] != 0x65 {
		t.Fatalf("the payload moved: %v %x", err, p.Payload)
	}
	if got.Layer(0, 7) != 10 || got.Layer(1, 7) != 20 || got.Layer(All, 7) != 7 {
		t.Fatal("Layer picks the wrong count")
	}
	if (Mark{TID: 1}).Class() != 1 || (Mark{TID: 3}).Class() != All {
		t.Fatal("Class")
	}
}

func TestFindAmongOtherElements(t *testing.T) {
	want := Mark{TID: 1, End: true, Key: false, Index: 4, Count: 5, L0: 3, L1: 4}
	b := marked(t, want, map[uint8][]byte{1: []byte("0"), 3: {1, 2, 3}})
	if got, _, ok := Find(b); !ok || got != want {
		t.Fatalf("Find = %+v %v", got, ok)
	}
}

func TestFindIgnoresUnmarked(t *testing.T) {
	plain, _ := (&rtp.Packet{Header: rtp.Header{Version: 2, SequenceNumber: 1}, Payload: []byte{1}}).Marshal()
	p := rtp.Packet{Header: rtp.Header{Version: 2, SequenceNumber: 1}, Payload: []byte{1}}
	p.Header.Extension, p.Header.ExtensionProfile = true, profileOneByte
	_ = p.Header.SetExtension(ExtensionID, []byte{1, 2}) // same ID, another length: not ours
	other, _ := p.Marshal()
	for name, b := range map[string][]byte{"plain": plain, "foreign": other, "short": {0x90, 0, 0}, "truncated": other[:15]} {
		if _, _, ok := Find(b); ok {
			t.Fatalf("%s: found a mark", name)
		}
	}
}

// A mark whose index lies outside its frame, or whose frame is larger than any can be, is not taken:
// the packet goes as an unmarked one.
func TestFindRefusesAnInsaneMark(t *testing.T) {
	for _, m := range []Mark{
		{TID: 0, Index: 0, Count: 0},
		{TID: 0, Index: 3, Count: 3},
		{TID: 1, Index: 60000, Count: 2},
		{TID: 2, Index: 0, Count: MaxFrameUnits + 1},
	} {
		if _, _, ok := Find(marked(t, m, nil)); ok {
			t.Errorf("an insane mark was taken: %+v", m)
		}
	}
	for _, m := range []Mark{{Index: 0, Count: 1}, {Index: MaxFrameUnits - 1, Count: MaxFrameUnits}} {
		if _, _, ok := Find(marked(t, m, nil)); !ok {
			t.Errorf("a sane mark was refused: %+v", m)
		}
	}
}

// Strip blanks an element that looks like the mark, whatever it says, and keeps the rest of the
// packet and its other elements.
func TestStripRemovesTheMark(t *testing.T) {
	mid := []byte{'0'}
	for _, m := range []Mark{{TID: 2, Index: 0, Count: 3}, {TID: 0, Index: 9, Count: 2}} {
		b := marked(t, m, map[uint8][]byte{1: mid})
		out := Strip(b)
		if _, _, ok := Find(out); ok {
			t.Fatal("the mark survived")
		}
		if _, ok := element(out, ExtensionID, DataLen); ok {
			t.Fatal("an element with the mark's ID survived")
		}
		var p rtp.Packet
		if err := p.Unmarshal(out); err != nil {
			t.Fatalf("a stripped packet must still parse: %v", err)
		}
		if got := p.Header.GetExtension(1); string(got) != string(mid) {
			t.Fatalf("another element was lost: %q", got)
		}
		if string(p.Payload) != string([]byte{0x65, 1, 2, 3}) {
			t.Fatal("the payload changed")
		}
		if _, _, ok := Find(b); ok != (m.Index < m.Count) {
			t.Fatal("Strip must not change its input")
		}
	}
	plain := []byte{0x80, 112, 0, 1, 0, 0, 0, 1, 0, 0, 0, 1, 0x65}
	if out := Strip(plain); &out[0] != &plain[0] {
		t.Fatal("a packet without a mark is not copied")
	}
}

// The recovery element rides beside the layer mark; the webview's capture loses both.
func TestRecoveryElement(t *testing.T) {
	p := rtp.Packet{Header: rtp.Header{Version: 2, Extension: true, ExtensionProfile: 0xBEDE}, Payload: []byte{1}}
	if err := p.Header.SetExtension(ExtensionID, Mark{Count: 1}.Data()); err != nil {
		t.Fatal(err)
	}
	plain, _ := p.Marshal()
	if _, ok := FindRecovery(plain); ok {
		t.Fatal("a packet without the element is not a recovery frame's")
	}
	if err := p.Header.SetExtension(RecoveryID, RecoveryData(0xdeadbeef)); err != nil {
		t.Fatal(err)
	}
	b, err := p.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if base, ok := FindRecovery(b); !ok || base != 0xdeadbeef {
		t.Fatalf("base %x, %v", base, ok)
	}
	if _, _, ok := Find(b); !ok {
		t.Fatal("the mark is gone")
	}
	s := Strip(b)
	if _, ok := FindRecovery(s); ok {
		t.Fatal("Strip left the recovery element")
	}
	if _, _, ok := Find(s); ok {
		t.Fatal("Strip left the mark")
	}
}
