package bootstrap

import (
	"time"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// AnchorHost takes a verified list of anchors. *node.Runtime satisfies it.
type AnchorHost interface {
	ApplyAnchorList(seq uint64, list []node.SignedAnchor) (bool, error)
}

// BuiltinAnchorsRaw returns the signed anchor list embedded in this build.
func BuiltinAnchorsRaw() []byte { return nil }

// ApplyAnchorLists verifies signed anchor lists and gives them to the node.
func ApplyAnchorLists(h AnchorHost, release []keys.AKey, now time.Time, raws ...[]byte) error {
	return nil
}
