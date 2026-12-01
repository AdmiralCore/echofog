package frame

import (
	"bytes"
	"net/netip"
	"testing"
)

func mask33() []byte { return append([]byte{0x02}, bytes.Repeat([]byte{7}, 32)...) }

func TestPunchOfferMaskRoundTrip(t *testing.T) {
	in := PunchOffer{Addrs: []netip.AddrPort{netip.MustParseAddrPort("203.0.113.5:61000")}, Nonce: 9, Mask: mask33()}
	got, err := ParsePunchOffer(in.Append(nil))
	if err != nil || !bytes.Equal(got.Mask, in.Mask) || got.Nonce != 9 || len(got.Addrs) != 1 {
		t.Fatalf("%+v, %v", got, err)
	}
}

// A key of another length is no key: the frame is malformed.
func TestPunchOfferMaskOfAnotherLength(t *testing.T) {
	for _, n := range []int{1, 32, 34} {
		b := PunchOffer{Nonce: 1, Mask: bytes.Repeat([]byte{2}, n)}.Append(nil)
		if o, err := ParsePunchOffer(b); err == nil {
			t.Errorf("a mask of %d bytes was taken: %+v", n, o)
		}
	}
}

// The largest offer, four IPv6 addresses, every birthday field and the key, fits the frame.
func TestPunchOfferWithEverythingFitsItsFrame(t *testing.T) {
	o := PunchOffer{Nonce: 1<<64 - 1, Nat: 3, PortLo: 65535, PortHi: 65535, Samples: 1 << 30, Mode: 5, Mask: mask33()}
	for i := range MaxPunchAddrs {
		a := netip.MustParseAddr("2001:db8:ffff:ffff:ffff:ffff:ffff:ffff")
		o.Addrs = append(o.Addrs, netip.AddrPortFrom(a, uint16(65535-i)))
	}
	b := o.Append(nil)
	if len(b) > 256 {
		t.Fatalf("%d bytes, the frame allows 256", len(b))
	}
	got, err := ParsePunchOffer(b)
	if err != nil || !bytes.Equal(got.Mask, o.Mask) || len(got.Addrs) != MaxPunchAddrs {
		t.Fatalf("%+v, %v", got, err)
	}
}
