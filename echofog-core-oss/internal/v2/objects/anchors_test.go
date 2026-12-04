package objects

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

func anchorOf(n byte) Anchor {
	a := Anchor{Operator: OperatorOurs}
	copy(a.Node[:], bytes.Repeat([]byte{n}, 32))
	copy(a.HS[:], bytes.Repeat([]byte{n + 1}, 32))
	copy(a.MaskKey[:], bytes.Repeat([]byte{n + 2}, 32))
	a.Addrs = []*pb.Addr{{Suite: SuiteNoise3, Host: "192.0.2.1", Port: 4430, Mask: 1}}
	return a
}

var anchorsNow = time.Unix(1_800_000_000, 0)

func anchorsEnd() uint64 { return uint64(anchorsNow.Unix()) + 10*day }

func TestAnchorsRoundTrip(t *testing.T) {
	s := testSigner(t, "anchors")
	two := []Anchor{anchorOf(1), anchorOf(20)}
	two[1].Operator = OperatorVolunteer
	raw, err := SealAnchors(s, 5, anchorsEnd(), two)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > MaxAnchorsObject {
		t.Fatalf("%d bytes", len(raw))
	}
	for _, known := range []uint64{0, 4, 5} {
		a, err := VerifyAnchors(raw, anchorsNow, known)
		if err != nil {
			t.Fatalf("known seq %d: %v", known, err)
		}
		if a.Seq != 5 || a.NotAfter != anchorsEnd() || a.NodeID != s.Public().ID() || !a.Account.Equal(s.Public()) || len(a.List) != 2 {
			t.Fatalf("%+v", a)
		}
		g := a.List[1]
		if g.Node != two[1].Node || g.HS != two[1].HS || g.MaskKey != two[1].MaskKey || g.Operator != OperatorVolunteer ||
			len(g.Addrs) != 1 || g.Addrs[0].GetHost() != "192.0.2.1" || g.Addrs[0].GetPort() != 4430 {
			t.Fatalf("%+v", g)
		}
	}
	if _, err := VerifyAnchors(raw, anchorsNow, 6); !errors.Is(err, ErrOldSeq) {
		t.Fatalf("older than the known one: %v", err)
	}
	if _, err := VerifyAnchors(raw, anchorsNow.Add(11*24*time.Hour), 0); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired: %v", err)
	}
}

func TestAnchorsBadSignature(t *testing.T) {
	raw, err := SealAnchors(testSigner(t, "anchors"), 1, anchorsEnd(), []Anchor{anchorOf(1)})
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []int{len(raw) - 1, len(raw) - 80} {
		bad := bytes.Clone(raw)
		bad[at] ^= 1
		if _, err := VerifyAnchors(bad, anchorsNow, 0); err == nil {
			t.Fatalf("byte %d changed and accepted", at)
		}
	}
}

func TestAnchorsLimits(t *testing.T) {
	s := testSigner(t, "anchors")
	with := func(f func(a []Anchor) []Anchor) error {
		_, err := SealAnchors(s, 1, anchorsEnd(), f([]Anchor{anchorOf(1), anchorOf(20)}))
		return err
	}
	if err := with(func(a []Anchor) []Anchor { return a }); err != nil {
		t.Fatal(err)
	}
	four := func(a []Anchor) []Anchor {
		for len(a[0].Addrs) < MaxAnchorAddrs {
			a[0].Addrs = append(a[0].Addrs, a[0].Addrs[0])
		}
		return a
	}
	if err := with(four); err != nil {
		t.Fatalf("four addresses: %v", err)
	}
	bad := map[string]func(a []Anchor) []Anchor{
		"no anchor":        func([]Anchor) []Anchor { return nil },
		"three anchors":    func(a []Anchor) []Anchor { return append(a, anchorOf(40)) },
		"five addresses":   func(a []Anchor) []Anchor { a = four(a); a[0].Addrs = append(a[0].Addrs, a[0].Addrs[0]); return a },
		"no address":       func(a []Anchor) []Anchor { a[0].Addrs = nil; return a },
		"the same node":    func(a []Anchor) []Anchor { a[1].Node = a[0].Node; return a },
		"no node":          func(a []Anchor) []Anchor { a[0].Node = [32]byte{}; return a },
		"unknown operator": func(a []Anchor) []Anchor { a[0].Operator = 3; return a },
		"no operator":      func(a []Anchor) []Anchor { a[0].Operator = 0; return a },
		"no port":          func(a []Anchor) []Anchor { a[0].Addrs = []*pb.Addr{{Suite: SuiteNoise3, Host: "h", Mask: 1}}; return a },
		"no suite":         func(a []Anchor) []Anchor { a[0].Addrs = []*pb.Addr{{Host: "h", Port: 1, Mask: 1}}; return a },
		"another mask": func(a []Anchor) []Anchor {
			a[0].Addrs = []*pb.Addr{{Suite: SuiteNoise3, Host: "h", Port: 1, Mask: 2}}
			return a
		},
		"too large": func(a []Anchor) []Anchor {
			long := &pb.Addr{Suite: SuiteNoise3, Host: strings.Repeat("h", 200), Port: 1, Mask: 1}
			a[0].Addrs = []*pb.Addr{long, long}
			a[1].Addrs = []*pb.Addr{long}
			return a
		},
	}
	for name, f := range bad {
		if err := with(f); err == nil {
			t.Errorf("%s: sealed", name)
		}
	}
	// a received object above 640 bytes is refused before anything else
	big := sealRaw(LabelAnchors, s, 1, anchorsEnd(), make([]byte, 600))
	if _, err := VerifyAnchors(big, anchorsNow, 0); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("%d bytes: %v", len(big), err)
	}
}
