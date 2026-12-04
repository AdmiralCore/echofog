package node

import (
	"context"
	"net/netip"
	"time"

	"github.com/echofog/echofog-core/internal/v2/store"
)

// VolunteerCheckEvery is the time between two checks of a candidate.
const VolunteerCheckEvery = 30 * time.Minute

// The steps of the self-check.
const (
	CheckPublicIP = "public-ip"
	CheckPort     = "port"
	CheckOutside  = "outside"
	CheckAlwaysOn = "always-on"
)

// SelfCheckInput is what the self-check looks at.
type SelfCheckInput struct {
	Public   netip.Addr
	PortOpen bool
	Outside  func(context.Context) error
	AlwaysOn bool
}

// SelfCheckResult is its answer.
type SelfCheckResult struct {
	Offer  bool
	Failed []string
}

// SelfCheck says whether the volunteer role may be offered.
func SelfCheck(context.Context, SelfCheckInput) SelfCheckResult { return SelfCheckResult{} }

// VolunteerBookConfig configures a VolunteerBook.
type VolunteerBookConfig struct {
	Now    func() time.Time
	KV     store.KV
	Found  func() []AnchorCandidate
	Ours   func() [][32]byte
	Alive  func(context.Context, [32]byte) bool
	Report func([32]byte, bool)
}

// VolunteerBook watches the candidates.
type VolunteerBook struct{ cfg VolunteerBookConfig }

// NewVolunteerBook builds a book.
func NewVolunteerBook(cfg VolunteerBookConfig) *VolunteerBook { return &VolunteerBook{cfg: cfg} }

// Check runs one round.
func (b *VolunteerBook) Check(context.Context) {}

// Pool are the candidates that may be chosen from.
func (b *VolunteerBook) Pool() []AnchorCandidate { return nil }
