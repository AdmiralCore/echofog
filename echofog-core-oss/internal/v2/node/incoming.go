package node

// Failure classes of an incoming session for the node's refusal journal. A class never names an
// address, an entry line, a key or a device id: the journal says why a session was not admitted,
// not who tried.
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

// IncomingRefusalClass maps the error of a refused incoming session to its journal class.
func IncomingRefusalClass(err error, hidden bool) string { return "" }

// logIncomingRefusal writes one journal line for a refused incoming session.
func (r *Runtime) logIncomingRefusal(err error, class string) {}
