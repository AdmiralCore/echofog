package main

import (
	"testing"
	"time"

	"github.com/pion/rtp"

	"github.com/echofog/echofog-core/internal/services/call/media"
)

func annexB(nals ...[]byte) []byte {
	var b []byte
	for _, n := range nals {
		b = append(b, 0, 0, 0, 1)
		b = append(b, n...)
	}
	return b
}

func TestAccessUnitSizesSplitsAtDelimitersAndFindsKeys(t *testing.T) {
	aud := []byte{0x09, 0xf0}
	idr := append([]byte{0x65, 0x88}, make([]byte, 100)...)
	p := append([]byte{0x41, 0x9a}, make([]byte, 40)...)
	stream := annexB(aud, []byte{0x67, 1, 2}, []byte{0x68, 3}, idr, aud, p, aud, p)
	got := accessUnitSizes(stream)
	if len(got) != 3 {
		t.Fatalf("%d units, want 3: %+v", len(got), got)
	}
	if !got[0].Key || got[1].Key || got[2].Key {
		t.Fatalf("key flags %+v", got)
	}
	total := 0
	for _, f := range got {
		total += f.Size
	}
	if total != len(stream) {
		t.Fatalf("units add up to %d bytes of %d", total, len(stream))
	}
}

func TestFrameCarriesItsStampAndSize(t *testing.T) {
	noise := slNoise()
	pz := &slPacketizer{mtu: 1100, ssrc: 1, seq: 65530}
	for _, size := range []int{300, 5000, 60000} {
		au := buildAU(slFrame{Size: size, Key: size > 1000}, 42, 123456789, 0, noise)
		if d := len(au) - size; d < -8 || d > 8 {
			t.Fatalf("frame of %d bytes is %d", size, len(au))
		}
		pkts := pz.packets(au, 90000, 0, false, true, true)
		var first rtp.Packet
		if err := first.Unmarshal(pkts[0]); err != nil {
			t.Fatal(err)
		}
		st, ok := parseStamp(first.Payload)
		if !ok || st.Frame != 42 || st.NS != 123456789 {
			t.Fatalf("stamp %+v ok=%v", st, ok)
		}
		var last rtp.Packet
		_ = last.Unmarshal(pkts[len(pkts)-1])
		if !last.Marker {
			t.Fatal("the last packet has no marker")
		}
		for _, b := range pkts {
			if len(b) > 1100 {
				t.Fatalf("packet of %d bytes over the mtu", len(b))
			}
		}
	}
}

// unit makes the delivered unit of one packet of a frame.
func unit(pz *slPacketizer, stream string, n uint32, size int, now time.Time, drop map[int]bool, noise []byte) []*media.MediaPacket {
	au := buildAU(slFrame{Size: size}, n, now.UnixNano(), 0, noise)
	var out []*media.MediaPacket
	for i, b := range pz.packets(au, n*1500, 0, false, false, true) {
		if drop[i] {
			continue
		}
		out = append(out, &media.MediaPacket{Kind: media.FrameVideo, StreamID: stream, Payload: b})
	}
	return out
}

func TestViewerCountsFramesGapsAndFreezes(t *testing.T) {
	v := newSLViewer(0)
	pz := &slPacketizer{mtu: 1100, ssrc: 1}
	noise := slNoise()
	v.watch("s", 16*time.Millisecond, time.Now())
	feed := func(n uint32, size int, drop map[int]bool) {
		for _, p := range unit(pz, "s", n, size, time.Now(), drop, noise) {
			v.onMedia(p)
		}
	}
	for n := uint32(0); n < 20; n++ {
		feed(n, 3000, nil)
		time.Sleep(5 * time.Millisecond)
	}
	r, ok := v.result("s", 0)
	if !ok || r.Frames != 20 || r.PacketGaps != 0 || r.DamagedFrame != 0 || r.Freezes != 0 {
		t.Fatalf("clean: %+v", r)
	}
	if r.LatP95 > 50 {
		t.Fatalf("latency %v on a local feed", r.LatP95)
	}
	// a lost packet in the middle of a frame is a gap and a damaged frame
	feed(20, 3000, map[int]bool{1: true})
	feed(21, 3000, nil)
	r, _ = v.result("s", 0)
	if r.PacketGaps != 1 || r.DamagedFrame != 1 {
		t.Fatalf("gap: %+v", r)
	}
	// a 300 ms stall is one freeze
	time.Sleep(300 * time.Millisecond)
	feed(22, 3000, nil)
	r, _ = v.result("s", 0)
	if r.Freezes != 1 || r.FreezeMaxMS < 290 || len(r.FreezeEv) != 1 {
		t.Fatalf("freeze: %+v", r)
	}
}

func TestSlowViewerReadsLate(t *testing.T) {
	v := newSLViewer(30 * time.Millisecond)
	pz := &slPacketizer{mtu: 1100, ssrc: 1}
	noise := slNoise()
	start := time.Now()
	for _, p := range unit(pz, "s", 0, 800, start, nil, noise) {
		v.onMedia(p)
	}
	if time.Since(start) < 30*time.Millisecond {
		t.Fatal("a slow viewer did not wait")
	}
}
