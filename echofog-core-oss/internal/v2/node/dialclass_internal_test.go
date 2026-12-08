package node

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/relay"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// The refusals a redial after a drop can meet have a class of their own, so the journal does not
// answer "other" (LINK-DROP-CLASS-1). Each error is wrapped the way the dial path wraps it.
func TestDialFailureClassesOfARedial(t *testing.T) {
	t.Parallel()
	until := time.Unix(1_800_000_120, 0)
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"pair backoff", fmt.Errorf("node: no carrier attempt allowed: %w", &session.PathBackoffError{Until: until}), FailBackoff},
		{"pair limit", fmt.Errorf("node: no carrier attempt allowed: %w", &session.PathLimitError{Limit: 2}), FailPathLimit},
		{"relay required", fmt.Errorf("%w: %w", errCarrierDial, carrier.ErrNeedRelay), FailNeedRelay},
		{"no carrier opened", fmt.Errorf("%w: %w", errCarrierDial, errors.New("refused by 203.0.113.7")), FailNoCarrier},
		{"carrier ran out of time", fmt.Errorf("%w: %w", errCarrierDial, context.DeadlineExceeded), FailTimeout},
		{"rejected by the peer", fmt.Errorf("session: %w", &session.ErrRejected{Reason: handshake.ReasonPolicy}), FailRejected},
		{"policy before carrier", fmt.Errorf("%w: %w", errCarrierDial, errPolicyBlocked), FailPolicy},
		{"refused by the relay", throughRelayToo(fmt.Errorf("%w: %w", errCarrierDial, carrier.ErrNeedRelay), &relay.RefusedError{Reason: relay.ReasonUnavailable}), FailRelayRefused},
		{"over the relay's limit", throughRelayToo(errPolicyBlocked, &relay.RefusedError{Reason: relay.ReasonLimit}), FailRelayLimit},
		{"no relay to ask", throughRelayToo(fmt.Errorf("%w: %w", errCarrierDial, carrier.ErrNeedRelay), relay.ErrNoRelay), FailNeedRelay},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DialFailureClass(tc.err); got != tc.want {
				t.Fatalf("class = %q, want %q", got, tc.want)
			}
		})
	}
}
