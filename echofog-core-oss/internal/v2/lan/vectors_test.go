package lan

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"os"
	"testing"
)

const (
	vectorCopy = "testdata/auto-lan.json"
	vectorSpec = "../../../../docs/protocol/v2/vectors/auto-lan.json"
)

type vecFile struct {
	Pair struct {
		HSAPriv, HSBPriv, HSAPub, HSBPub, DH, KPair string
		Epoch                                       uint64
		KTag, KSeal, KTagPrev, KTagNext             string
		DirAB, DirBA                                byte
	} `json:"pair"`
	Beacon struct {
		SrcIP16, N, Tag string
		Slots           []string
		RealSlot        int `json:"real_slot"`
		Pad, Packet     string
	} `json:"beacon"`
	Probe struct{ N2, Plain, Packet string } `json:"probe"`
	Ack   struct{ N2, Plain, Packet string } `json:"ack"`
	Neg   []struct {
		Name, Tag string
	} `json:"negative"`
}

func hx(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// R23: the format vectors match the code and the spec's copy.
func TestVectors(t *testing.T) {
	raw, err := os.ReadFile(vectorCopy)
	if err != nil {
		t.Fatalf("vector copy missing: %v", err)
	}
	if spec, err := os.ReadFile(vectorSpec); err == nil {
		if !bytes.Equal(bytes.ReplaceAll(spec, []byte("\r\n"), []byte("\n")), bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))) {
			t.Fatal("the copy in testdata differs from the spec's")
		}
	}
	var v vecFile
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	pa, pb := hx(t, v.Pair.HSAPub), hx(t, v.Pair.HSBPub)
	dh := hx(t, v.Pair.DH)
	k := DerivePair(dh, pa, pb)
	if hex.EncodeToString(k[:]) != v.Pair.KPair {
		t.Fatal("K_pair")
	}
	if k2 := DerivePair(dh, pb, pa); k2 != k {
		t.Fatal("K_pair not symmetric")
	}
	e := v.Pair.Epoch
	tk, sk := TagKey(k, e), SealKey(k, e)
	if hex.EncodeToString(tk[:]) != v.Pair.KTag || hex.EncodeToString(sk[:]) != v.Pair.KSeal {
		t.Fatal("epoch keys")
	}
	if p := TagKey(k, e-1); hex.EncodeToString(p[:]) != v.Pair.KTagPrev {
		t.Fatal("prev epoch key")
	}
	if p := TagKey(k, e+1); hex.EncodeToString(p[:]) != v.Pair.KTagNext {
		t.Fatal("next epoch key")
	}
	if Dir(pa, pb) != v.Pair.DirAB || Dir(pb, pa) != v.Pair.DirBA {
		t.Fatal("dir")
	}
	var src, n [16]byte
	copy(src[:], hx(t, v.Beacon.SrcIP16))
	copy(n[:], hx(t, v.Beacon.N))
	tag := BeaconTag(tk, v.Pair.DirAB, src, n)
	if hex.EncodeToString(tag[:]) != v.Beacon.Tag {
		t.Fatal("beacon tag")
	}
	var slots [SlotsPerBeacon][8]byte
	for i, s := range v.Beacon.Slots {
		copy(slots[i][:], hx(t, s))
	}
	if slots[v.Beacon.RealSlot] != tag {
		t.Fatal("the real slot is not the tag")
	}
	var pad [16]byte
	copy(pad[:], hx(t, v.Beacon.Pad))
	pkt := AssembleBeacon(n, slots, pad)
	if hex.EncodeToString(pkt[:]) != v.Beacon.Packet {
		t.Fatal("beacon packet")
	}
	// probe and ack
	for _, c := range []struct {
		kind, dir         byte
		hsS, hsR          []byte
		n2, plain, packet string
	}{
		{KindProbe, v.Pair.DirBA, pb, pa, v.Probe.N2, v.Probe.Plain, v.Probe.Packet},
		{KindAck, v.Pair.DirAB, pa, pb, v.Ack.N2, v.Ack.Plain, v.Ack.Packet},
	} {
		var n2 [16]byte
		var plain [56]byte
		copy(n2[:], hx(t, c.n2))
		copy(plain[:], hx(t, c.plain))
		got := SealPacket(c.kind, c.dir, tk, sk, c.hsS, c.hsR, n2, plain)
		if hex.EncodeToString(got[:]) != c.packet {
			t.Fatalf("packet of kind %#x", c.kind)
		}
		if p, ok := OpenPacket(c.kind, c.dir, tk, sk, c.hsS, c.hsR, got[:]); !ok || p != plain {
			t.Fatal("open")
		}
	}
	// negative: a tag made with another epoch, source, or direction is not the slot
	for _, ng := range v.Neg {
		if ng.Tag == v.Beacon.Tag {
			t.Fatalf("negative %q equals the good tag", ng.Name)
		}
	}
	_ = netip.Addr{}
}
