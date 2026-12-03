package frame

import (
	"bytes"
	"testing"
)

// The reference bytes of DGRAM_ATTACH (services.md §6.2): path 2, circuit 305419896, 1160 bytes of room.
const dgramAttachPayload = "080210f8acd19101188809"

func TestDgramAttachReferenceBytes(t *testing.T) {
	a := DgramAttach{PathID: 2, CID: 0x12345678, MaxPayload: 1160}
	want := unhex(t, dgramAttachPayload)
	if got := a.Append(nil); !bytes.Equal(got, want) {
		t.Fatalf("encoded %x, want %x", got, want)
	}
	got, err := ParseDgramAttach(want)
	if err != nil || got != a {
		t.Fatalf("parsed %+v, %v", got, err)
	}
	frameBytes := AppendFrame(nil, Frame{Type: TypeDgramAttach, Payload: want})
	if !bytes.Equal(frameBytes, unhex(t, "0f000b"+dgramAttachPayload)) {
		t.Fatalf("frame %x", frameBytes)
	}
}

// The frame is known, valid on the control stream once relay-datagram was negotiated, and at most 32 bytes.
func TestDgramAttachIsInTheRegistry(t *testing.T) {
	info, ok := SessionType(TypeDgramAttach)
	if !ok || info.Name != "DGRAM_ATTACH" || info.Max != 32 || info.Where != WhereControl || info.Feature != FeatureRelayDatagram {
		t.Fatalf("registry entry %+v %v", info, ok)
	}
}

// The largest frame the fields allow fits the limit.
func TestDgramAttachLargestFitsItsLimit(t *testing.T) {
	a := DgramAttach{PathID: 1<<64 - 1, CID: 1<<62 - 1, MaxPayload: 1<<32 - 1}
	b := a.Append(nil)
	if len(b) > 32 {
		t.Fatalf("%d bytes, the limit is 32", len(b))
	}
	got, err := ParseDgramAttach(b)
	if err != nil || got != a {
		t.Fatalf("%+v %v", got, err)
	}
}

// A circuit ID of 0 names no circuit, and a field of the wrong type or a tag out of order is malformed;
// a field nobody knows is skipped.
func TestDgramAttachMalformed(t *testing.T) {
	for name, hex := range map[string]string{
		"no circuit":      "0802",
		"zero circuit":    "08021000",
		"empty":           "",
		"wrong type":      "0a0100",
		"out of order":    "1005080a",
		"truncated":       "1080",
		"max over 32 bit": "1001188080808010",
	} {
		if a, err := ParseDgramAttach(unhex(t, hex)); err == nil {
			t.Errorf("%s: taken as %+v", name, a)
		}
	}
	if a, err := ParseDgramAttach(unhex(t, "0802100520ff01")); err != nil || a.CID != 5 || a.PathID != 2 {
		t.Fatalf("a field of a later version breaks it: %+v %v", a, err)
	}
}
