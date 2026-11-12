package node

import (
	"context"
	"errors"
	"net"

	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// Failure classes of an incoming session for the node's refusal journal. A class never names an
// address, an entry line, a key or a device id: the journal says why a session was not admitted,
// not who tried. They are the server-side counterpart of DialFailureClass (V2-FIELD-1).
const (
	IncomingNoCover   = "no-cover"   // a hidden node closes every session that has no pass
	IncomingSuite     = "suite"      // no common version or carrier suite
	IncomingHandshake = "handshake"  // malformed or refused handshake
	IncomingAccess    = "access"     // the pass could not be booked
	IncomingRateLimit = "rate-limit" // a per-source or per-node limit refused the session
	IncomingPolicy    = "policy"     // a ban, a route policy or a suspension
	IncomingTimeout   = "timeout"    // the handshake ran out of time
	IncomingOther     = "other"      // nothing more precise; still never the peer
)

// IncomingRefusalClass maps the error of a refused incoming session to its journal class. The
// checks are ordered: a rejection's reason is more precise than the silent close it may wrap.
//
// Two refusals are indistinguishable here without changing the protocol layer: a per-source limit
// inside session.Limits and a timeout both come back as ErrSilent (session wraps its cause with %v,
// not %w). A hidden node closes such a session silently, so the same error is "no-cover" there;
// every other node maps it to "handshake". The rate-limit class covers the node's own limits and the
// REJECT{overloaded|rate-limited} replies.
func IncomingRefusalClass(err error, hidden bool) string {
	if err == nil {
		return IncomingOther
	}
	var rejected *session.ErrRejected
	if errors.As(err, &rejected) {
		switch rejected.Reason {
		case handshake.ReasonSuite, handshake.ReasonVersion:
			return IncomingSuite
		case handshake.ReasonOverloaded, handshake.ReasonRateLimited:
			return IncomingRateLimit
		case handshake.ReasonPolicy, handshake.ReasonBanned:
			return IncomingPolicy
		case handshake.ReasonInternal:
			return IncomingOther
		default:
			return IncomingHandshake
		}
	}
	switch {
	case errors.Is(err, session.ErrBanned):
		return IncomingPolicy
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return IncomingTimeout
	case errors.Is(err, session.ErrConfig):
		return IncomingOther
	case errors.Is(err, session.ErrSilent):
		if hidden {
			return IncomingNoCover
		}
		return IncomingHandshake
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return IncomingTimeout
	}
	return IncomingOther
}

// logIncomingRefusal writes one journal line: the class, and for a protocol rejection its numeric
// reason. The error itself is not logged: its text may carry an address or a card detail.
func (r *Runtime) logIncomingRefusal(err error, class string) {
	attrs := []any{"class", class}
	var rejected *session.ErrRejected
	if errors.As(err, &rejected) {
		attrs = append(attrs, "reason", rejected.Reason)
	}
	r.log.Debug("node: incoming session refused", attrs...)
}
