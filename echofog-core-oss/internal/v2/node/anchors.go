package node

import (
	"time"

	"github.com/echofog/echofog-core/internal/v2/store"
)

// AnchorHysteresis is how long a chosen anchor must be out of reach before another takes its place.
const AnchorHysteresis = 30 * time.Minute

// AnchorCount is how many anchors an account receives mail on.
const AnchorCount = 2

// AnchorCandidate is an anchor the account may choose.
type AnchorCandidate struct {
	ID        [32]byte
	Volunteer bool
	// Provider names who hosts it (an autonomous system or an operator); empty: not known.
	Provider string
}

// AnchorChooserConfig configures an AnchorChooser.
type AnchorChooserConfig struct {
	Account [32]byte
	// Pool are the anchors of the signed list and those of the build.
	Pool func() []AnchorCandidate
	// Volunteers are the voluntary anchors; nil: none yet.
	Volunteers func() []AnchorCandidate
	Now        func() time.Time
	// KV keeps the choice over a restart; nil: it is not kept.
	KV store.KV
}

// AnchorChooser keeps the choice of the account's anchors.
type AnchorChooser struct{ cfg AnchorChooserConfig }

// NewAnchorChooser builds a chooser.
func NewAnchorChooser(cfg AnchorChooserConfig) *AnchorChooser { return &AnchorChooser{cfg: cfg} }

// Choose returns the anchors in force.
func (c *AnchorChooser) Choose() [][32]byte { return nil }

// Report tells whether an anchor answered.
func (c *AnchorChooser) Report(id [32]byte, ok bool) {}
