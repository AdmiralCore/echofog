package bootstrap

import (
	_ "embed"
	"errors"
	"fmt"
	"time"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// AnchorHost takes a verified list of anchors. *node.Runtime satisfies it.
type AnchorHost interface {
	ApplyAnchorList(seq uint64, list []node.SignedAnchor) (bool, error)
}

// Signed anchor list of the release. As release/list.bin it is empty in the OSS source tree.
//
//go:embed release/anchors.bin
var builtinAnchors []byte

// BuiltinAnchorsRaw returns the signed anchor list embedded in this build, empty when there is none.
// The bytes are not trusted here: ApplyAnchorLists checks the release signature and the term.
func BuiltinAnchorsRaw() []byte { return append([]byte(nil), builtinAnchors...) }

// ApplyAnchorLists verifies signed anchor lists, of the build, the settings or any other source, and
// gives the newest good one to the node, which takes it only above the seq in force. An empty raw is
// no list. The error reports every list refused.
func ApplyAnchorLists(h AnchorHost, release []keys.AKey, now time.Time, raws ...[]byte) error {
	var (
		best *AnchorList
		errs []error
	)
	for i, raw := range raws {
		if len(raw) == 0 {
			continue
		}
		l, err := OpenAnchorList(raw, release, now)
		if err != nil {
			errs = append(errs, fmt.Errorf("bootstrap: anchor list %d: %w", i+1, err))
			continue
		}
		if best == nil || l.Seq > best.Seq {
			best = l
		}
	}
	if best != nil {
		list := make([]node.SignedAnchor, len(best.Anchors))
		for i, a := range best.Anchors {
			list[i] = node.SignedAnchor{Node: a.Node, HS: a.HS, Operator: a.Operator, ASN: a.ASN}
			for _, e := range a.Addrs {
				list[i].Addrs = append(list[i].Addrs, node.BootstrapTarget{Addr: e.Addr, Mask: e.Mask})
			}
		}
		if _, err := h.ApplyAnchorList(best.Seq, list); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
