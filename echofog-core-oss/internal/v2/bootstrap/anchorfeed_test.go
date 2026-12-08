package bootstrap_test

import (
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/node"
)

type anchorHost struct {
	seq  uint64
	list []node.SignedAnchor
}

func (h *anchorHost) ApplyAnchorList(seq uint64, list []node.SignedAnchor) (bool, error) {
	if seq <= h.seq {
		return false, nil
	}
	h.seq, h.list = seq, list
	return true, nil
}

// The lists of a build and of the settings reach the node only under a release signature, and the
// newest of them stays.
func TestSignedAnchorListsReachTheNode(t *testing.T) {
	s := testSigner(t, 7)
	release := []keys.AKey{s.Public()}
	seal := func(signer *keys.Signer, seq uint64, nodes ...int) []byte {
		var lines []string
		for _, n := range nodes {
			lines = append(lines, anchorLine(n, "echofog", 2))
		}
		raw, err := bootstrap.SealAnchorList(signer, seq, anchorsTerm(), strings.Join(lines, "\n")+"\n")
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	h := &anchorHost{}
	err := bootstrap.ApplyAnchorLists(h, release, testNow, nil, seal(s, 5, 1, 2), seal(testSigner(t, 8), 9, 3), seal(s, 3, 4))
	if err == nil {
		t.Fatal("a list of a foreign key was not reported")
	}
	if h.seq != 5 || len(h.list) != 2 {
		t.Fatalf("seq %d, %d anchors", h.seq, len(h.list))
	}
	a := h.list[0]
	if a.Node[31] != 1 || a.HS == [32]byte{} || a.Operator != "echofog" || a.ASN != 64500 || len(a.Addrs) != 2 ||
		a.Addrs[0].Addr.GetPort() != 4430 || len(a.Addrs[0].Mask) == 0 {
		t.Fatalf("%+v", a)
	}
}

func TestSourceTreeEmbedsNoOfficialAnchors(t *testing.T) {
	if raw := bootstrap.BuiltinAnchorsRaw(); len(raw) != 0 {
		t.Fatalf("the OSS source tree embeds %d bytes in release/anchors.bin", len(raw))
	}
}
