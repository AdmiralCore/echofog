package carrier

import (
	"fmt"
	"net/netip"
	"net/url"
	"sort"
	"strings"

	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// AttemptKind says how one attempt reaches the peer.
type AttemptKind uint8

const (
	// AttemptCarrier dials the address with its L0 suite.
	AttemptCarrier AttemptKind = iota
	// AttemptRelay hands the link to a relay (guard mode): the card has no usable direct suite
	// for this side of the border (wire.md §1 D21 rule 4).
	AttemptRelay
)

func (k AttemptKind) String() string {
	if k == AttemptRelay {
		return "relay"
	}
	return "carrier"
}

// Attempt is one step of a carrier plan, in preference order: the first is tried first and the
// second starts after the happy-eyeballs delay (wire.md §1 rule 5).
type Attempt struct {
	Kind  AttemptKind
	Suite uint32
	Addr  *pb.Addr
}

// LocalInfo is what D21 needs to know about the initiator: its public addresses, the built-in
// offline country database, and the network profile flags.
type LocalInfo struct {
	// Addrs are the initiator's public addresses. They are compared with the responder's
	// addresses to establish "same country" (wire.md §1 rule 3); an empty list means every
	// responder is across a border. On mobile they come from the local_addrs callback, never
	// from net.Interfaces in this package.
	Addrs []netip.Addr
	// CountryOf maps an address to an ISO country code using the offline GeoIP database
	// (wire.md §1 rule 3). A nil function or an unknown address counts as a border.
	CountryOf func(netip.Addr) (string, bool)
	// UDPBlocked is the platforms.md §2 udp=blocked flag: only TCP suites are usable.
	UDPBlocked bool
	// Preferred overrides the built-in suite preference order. Suites named here are tried in
	// this order; the rest keep the default order.
	Preferred []uint32
	// OwnCountry is the initiator's own country as the runtime decided it (wire.md §1 rule 3: the
	// user's setting, or GeoIP of the confirmed public address). When set it replaces the GeoIP of
	// Addrs in the same-country test; the responder's country still comes from CountryOf only
	// (draft join-policy.md §2, JOIN-POLICY-SPEC-1).
	OwnCountry string
	// CountryUnknown is the user's choice "do not specify a country": every responder is across a
	// border, whatever Addrs or OwnCountry say (draft join-policy.md §2).
	CountryUnknown bool
}

// ErrBorderNoCamouflage is the named local refusal of D21 rule 4 when the card offers a direct
// suite only inside one country (noise3) and the responder is across a border or its country is
// unknown: no packet is sent. It wraps ErrNeedRelay, so a relay is still the fallback
// (draft join-policy.md §1).
var ErrBorderNoCamouflage = fmt.Errorf("%w: the card has no camouflaged suite for a link across a border", ErrNeedRelay)

// Refusal explains an empty direct plan: nil when Plan yields a carrier attempt,
// ErrBorderNoCamouflage when an address was left out only by the border rule, ErrNeedRelay
// otherwise (draft join-policy.md §1).
func Refusal(card *objects.Card, self LocalInfo) error {
	if card == nil || card.Body == nil {
		return ErrNeedRelay
	}
	for _, a := range Plan(card, self) {
		if a.Kind == AttemptCarrier {
			return nil
		}
	}
	for _, a := range planAttempts(card, self, true) {
		if a.Kind == AttemptCarrier {
			return ErrBorderNoCamouflage // the border alone left the suites out
		}
	}
	return ErrNeedRelay
}

// defaultPreference is the order used when LocalInfo.Preferred does not name a suite. Inside one
// country noise3 is the cheapest suite; across a border only the camouflaged suites remain.
var defaultPreference = []uint32{
	objects.SuiteNoise3,
	objects.SuiteReality2QUIC,
	objects.SuiteReality2TCP,
	objects.SuiteWS2,
}

// Plan is the pure implementation of the D21 carrier-selection rules (wire.md §1): it reads only
// the signed card and LocalInfo and spends no network calls. The result is ordered by preference;
// an AttemptRelay is the single element when the card offers no usable direct suite.
func Plan(card *objects.Card, self LocalInfo) []Attempt {
	return planAttempts(card, self, false)
}

// planAttempts is Plan; with borderless set every responder counts as one country, which is how Refusal tells a
// border-only refusal from a card with nothing usable at all (JOIN-POLICY-SPEC-1).
func planAttempts(card *objects.Card, self LocalInfo, borderless bool) []Attempt {
	if card == nil || card.Body == nil {
		return nil
	}
	addrs := card.Addrs()
	domestic := card.Body.GetFlags()&objects.FlagDomesticOnly != 0

	same := make([]bool, len(addrs))
	anySame := false
	for i, a := range addrs {
		same[i] = borderless || sameCountry(a, self)
		anySame = anySame || same[i]
	}

	out := make([]Attempt, 0, len(addrs))
	for i, a := range addrs {
		suite := a.GetSuite()
		if !knownSuite(suite) {
			continue
		}
		// Address-level requirements first: an unusable address is skipped regardless of the
		// border rules, so the plan never reports a suite it could not dial.
		switch suite {
		case objects.SuiteNoise3:
			// noise3 is published only in peer and invite cards (objects.md §3.2, wire.md §2.1).
			if card.Scope != objects.ScopePeer && card.Scope != objects.ScopeInvite {
				continue
			}
			if a.GetHost() == "" || a.GetPort() == 0 {
				continue
			}
		case objects.SuiteReality2QUIC, objects.SuiteReality2TCP:
			// No REALITY suite without the cover SNI from the card (wire.md §1 rule 6, V1),
			// and no guessed port: the address must carry both host and port.
			if objects.SuiteParams(a).GetSni() == "" {
				continue
			}
			if a.GetHost() == "" || a.GetPort() == 0 {
				continue
			}
		case objects.SuiteWS2:
			if a.GetUrl() == "" {
				continue
			}
		}

		border := !same[i]
		if self.UDPBlocked && isUDP(suite) {
			continue
		}
		// A card flag domestic-only is never dialed across a border (wire.md §1 rule 1).
		if domestic && border {
			continue
		}
		// Across a border (or an unknown country) only a camouflaged suite is allowed: this
		// covers both the server rule and the ordinary-user rule. noise3 is not camouflaged,
		// so it is confined to one country (wire.md §1 rules 1, 2, 4).
		if border && !isCamouflaged(suite) {
			continue
		}
		out = append(out, Attempt{Kind: AttemptCarrier, Suite: suite, Addr: a})
	}

	if len(out) == 0 {
		// A domestic-only card has no route at all when every address is across the border:
		// even a relay would have to reach it there.
		if domestic && !anySame {
			return nil
		}
		return []Attempt{{Kind: AttemptRelay}}
	}
	return orderAttempts(out, self.Preferred)
}

func knownSuite(s uint32) bool {
	switch s {
	case objects.SuiteNoise3, objects.SuiteReality2QUIC, objects.SuiteReality2TCP, objects.SuiteWS2:
		return true
	}
	return false
}

func isUDP(s uint32) bool {
	return s == objects.SuiteNoise3 || s == objects.SuiteReality2QUIC
}

// IsCamouflaged reports whether the suite carries a cover (wire.md §1: reality2-quic,
// reality2-tcp and ws2).
func IsCamouflaged(s uint32) bool { return isCamouflaged(s) }

func isCamouflaged(s uint32) bool {
	return s == objects.SuiteReality2QUIC || s == objects.SuiteReality2TCP || s == objects.SuiteWS2
}

// orderAttempts sorts attempts by suite preference, keeping the card's address order inside one
// suite.
func orderAttempts(atts []Attempt, preferred []uint32) []Attempt {
	rank := make(map[uint32]int, len(defaultPreference)+len(preferred))
	next := 0
	for _, s := range preferred {
		if _, ok := rank[s]; ok {
			continue
		}
		rank[s] = next
		next++
	}
	for _, s := range defaultPreference {
		if _, ok := rank[s]; ok {
			continue
		}
		rank[s] = next
		next++
	}
	sort.SliceStable(atts, func(i, j int) bool {
		return rank[atts[i].Suite] < rank[atts[j].Suite]
	})
	return atts
}

// ownNetwork reports an address that does not leave the machine or the local network: loopback
// (127/8, ::1), RFC 1918, ULA (fc00::/7) and link-local (169.254/16, fe80::/10). A packet to it
// crosses no border and no DPI of a country sees it, and a VPN tunnel over a private address masks
// itself (LOCAL-INVITE-1b). Deliberately not included: CGNAT 100.64/10 and the public blocks
// that only look like a private network (Radmin's 26/8): they are routed, can cross a border and
// stay under the rule of the border.
func ownNetwork(ip netip.Addr) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

// sameCountry reports positive knowledge that an address of the card and the initiator are in one
// country. Anything unknown is a border (wire.md §1 rule 3), except an address of the own network
// (ownNetwork): the rule looks at the destination only, never at the initiator's own address.
func sameCountry(a *pb.Addr, self LocalInfo) bool {
	remote := hostIP(a)
	if remote.IsValid() && ownNetwork(remote) {
		return true // also for the user who chose no country: such an address crosses no border
	}
	if self.CountryUnknown || self.CountryOf == nil {
		return false
	}
	if !remote.IsValid() {
		return false
	}
	rc, ok := self.CountryOf(remote)
	if !ok {
		return false
	}
	if self.OwnCountry != "" {
		return rc == self.OwnCountry // the setting is the initiator's country (wire.md §1 rule 3)
	}
	for _, la := range self.Addrs {
		if !la.IsValid() {
			continue
		}
		lc, ok := self.CountryOf(la.Unmap())
		if !ok {
			continue
		}
		if lc == rc {
			return true
		}
	}
	return false
}

// hostIP returns the address of a card address when it is a literal IP. DNS names (including
// ws2 URLs) are unknown to the offline database, so they count as a border.
func hostIP(a *pb.Addr) netip.Addr {
	host := a.GetHost()
	if a.GetSuite() == objects.SuiteWS2 {
		u, err := url.Parse(a.GetUrl())
		if err != nil {
			return netip.Addr{}
		}
		host = u.Hostname()
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil {
		return netip.Addr{}
	}
	return ip.Unmap()
}
