package node

import (
	"context"
	"errors"
	"fmt"
	"net"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/relay"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// Failure classes of a dial for the connection log (T11.2, V2-FIELD-1). A class never names an
// address, an entry line or a key: the log says why one entry gave nothing, not where it points.
const (
	FailPolicy     = "policy"     // the country policy left no allowed carrier
	FailBackground = "background" // the app is suspended in the background
	FailProxy      = "proxy"      // the configured proxy or its network is unusable
	FailNoAnswer   = "no-answer"  // a carrier connected but the peer closed or never answered
	FailBadEntry   = "bad-entry"  // the entry line or the card it names is not usable
	FailTimeout    = "timeout"    // the dial ran out of time
	FailOther      = "other"      // nothing more precise; still never the address
	FailBackoff    = "backoff"    // the carrier pair is inside a penalty window (H15)
	FailPathLimit  = "path-limit" // the carrier pair already holds its limit of carriers (H11)
	FailNeedRelay  = "need-relay" // no direct suite is left: only a relay could reach the peer
	FailNoCarrier  = "no-carrier" // no direct carrier could be opened
	FailRejected   = "rejected"   // the handshake was refused with a REJECT
	// FailBorder: D21 left no direct suite because the card has no camouflaged address for a link
	// across a border; nothing was sent (draft join-policy.md §1, JOIN-POLICY-SPEC-1).
	FailBorder = "border"
	// The direct way gave nothing and the relay refused the circuit: its answer is the reason.
	FailRelayRefused = "relay-refused"
	FailRelayLimit   = "relay-limit"
)

// throughRelayToo is the error of a dial that failed directly and then through a relay: both stay in
// it, for errors.Is and for whoever reads the text.
func throughRelayToo(direct, viaRelay error) error {
	return fmt.Errorf("%w; through a relay: %w", direct, viaRelay)
}

// DialFailureClass maps a dial error to one of the classes the journal names. The checks are
// ordered: a policy refusal that wraps a timeout is a policy refusal, and a proxy error that
// wraps a network error is a proxy error. A carrier that failed by running out of time is a
// timeout: "no-carrier" is left for the failures that say nothing more precise.
func DialFailureClass(err error) string {
	if err == nil {
		return ""
	}
	// The relay's answer comes last and says more than why the direct way was left.
	var refused *relay.RefusedError
	if errors.As(err, &refused) {
		if refused.Reason == relay.ReasonLimit {
			return FailRelayLimit
		}
		return FailRelayRefused
	}
	switch {
	case errors.Is(err, ErrNoDomesticEntry), errors.Is(err, ErrRouteUnsupported), errors.Is(err, errPolicyBlocked):
		return FailPolicy
	case errors.Is(err, ErrBackground):
		return FailBackground
	case errors.Is(err, ErrEgressConfig), errors.Is(err, ErrEgressNetwork):
		return FailProxy
	case errors.Is(err, ErrBootstrapTarget), errors.Is(err, ErrNoPeerCard), errors.Is(err, ErrPeerCard), errors.Is(err, ErrConfig):
		return FailBadEntry
	}
	var (
		backoff  *session.PathBackoffError
		limit    *session.PathLimitError
		rejected *session.ErrRejected
	)
	switch {
	case errors.As(err, &backoff):
		return FailBackoff
	case errors.As(err, &limit):
		return FailPathLimit
	case errors.As(err, &rejected):
		return FailRejected
	case errors.Is(err, carrier.ErrBorderNoCamouflage):
		return FailBorder // named before need-relay: it wraps it
	case errors.Is(err, carrier.ErrNeedRelay):
		return FailNeedRelay
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return FailTimeout
	case errors.Is(err, session.ErrSilent), errors.Is(err, ErrNoRoute), errors.Is(err, ErrNoSession):
		return FailNoAnswer
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return FailTimeout
	}
	if errors.Is(err, errCarrierDial) {
		return FailNoCarrier
	}
	return FailOther
}
