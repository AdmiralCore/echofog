package node

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/routepolicy"
)

// errPolicyBlocked marks "the country policy left no direct attempt" (T6.4). Like a failed carrier
// dial it lets the relay path take over, where the entry rule is enforced.
var errPolicyBlocked = errors.New("node: the country policy leaves no direct carrier")

// RouteReport is the rule applied to the last dial of a peer, for the connection report (T11.2).
type RouteReport struct {
	RuleID       string
	TableVersion string
	Net          routepolicy.NetClass
	// NetSource says whether the class is the user's setting or the platform's report (SURV-8).
	NetSource routepolicy.NetSource
	Dest      routepolicy.DestClass
	// ViaEntry: the first hop was an entry node inside the own country.
	ViaEntry bool
	// Country and CountrySource: the client's own country at that dial and where it came from.
	Country       string
	CountrySource CountrySource
	// Frozen: the network was marked frozen at that dial (T6.4d).
	Frozen bool
}

// SetNetClass sets the user's setting of the kind of the client's network (T6.4). It beats the
// platform report; NetUnknown removes it (ClearNetClass).
func (r *Runtime) SetNetClass(c routepolicy.NetClass) { r.userNet.Store(uint32(c)) }

// ClearNetClass removes the user's setting so the platform report applies again (SURV-8).
func (r *Runtime) ClearNetClass() { r.userNet.Store(0) }

// SetPlatformNetClass is the platform's report of the network class (the SIM or TRANSPORT_CELLULAR,
// T12.8). It applies while the user has no setting. The client carries no ASN database: the class
// never comes from the network (SURV-8).
func (r *Runtime) SetPlatformNetClass(c routepolicy.NetClass) { r.platNet.Store(uint32(c)) }

// NetClass returns the current kind of the client's network: the user's setting, else the platform
// report, else unknown (which counts as wired).
func (r *Runtime) NetClass() routepolicy.NetClass {
	if c := r.userNet.Load(); c != 0 {
		return routepolicy.NetClass(c)
	}
	return routepolicy.NetClass(r.platNet.Load())
}

// NetClassSource says where NetClass comes from.
func (r *Runtime) NetClassSource() routepolicy.NetSource {
	switch {
	case r.userNet.Load() != 0:
		return routepolicy.NetSourceUser
	case r.platNet.Load() != 0:
		return routepolicy.NetSourcePlatform
	}
	return routepolicy.NetSourceNone
}

// RouteReport returns the rule applied to the last dial of peer.
func (r *Runtime) RouteReport(peer DeviceID) (RouteReport, bool) {
	r.routeMu.Lock()
	defer r.routeMu.Unlock()
	rep, ok := r.routeInfo[peer]
	return rep, ok
}

const maxRouteReports = 256

func (r *Runtime) noteRoute(peer [32]byte, dec routepolicy.Decision, dest routepolicy.DestClass, viaEntry bool) {
	r.routeMu.Lock()
	defer r.routeMu.Unlock()
	if r.routeInfo == nil {
		r.routeInfo = map[DeviceID]RouteReport{}
	}
	if len(r.routeInfo) >= maxRouteReports {
		for k := range r.routeInfo { // a bounded map: drop an arbitrary old entry
			delete(r.routeInfo, k)
			break
		}
	}
	cc, src := r.OwnCountry()
	r.routeInfo[DeviceID(peer)] = RouteReport{RuleID: dec.RuleID, TableVersion: r.rulesNow().Version,
		Net: r.NetClass().Effective(), NetSource: r.NetClassSource(), Dest: dest, ViaEntry: viaEntry, Country: cc, CountrySource: src, Frozen: r.frozen()}
}

// addrCountry is the country of a card address; a DNS name or an unknown address has none, so it
// counts as foreign.
func (r *Runtime) addrCountry(a *pb.Addr) string {
	host := a.GetHost()
	if host == "" && a.GetUrl() != "" {
		if u, err := url.Parse(a.GetUrl()); err == nil {
			host = u.Hostname()
		}
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return ""
	}
	c, _ := r.Country(ip)
	return c
}

// cardRoute classifies a peer card by its most domestic address and returns the table row for it.
func (r *Runtime) cardRoute(card *objects.Card) (own string, dest routepolicy.DestClass, dec routepolicy.Decision) {
	own = r.ownCountry()
	dest = routepolicy.DestForeign
	for _, a := range card.Addrs() {
		if d := r.rulesNow().Classify(own, r.addrCountry(a)); d > dest {
			dest = d
		}
	}
	return own, dest, r.decide(own, dest)
}

// applyRoutePolicy drops the attempts that the country policy forbids. A probe may keep TCP
// attempts the policy would otherwise drop, with the byte budget of the row.
func (r *Runtime) applyRoutePolicy(card *objects.Card, attempts []carrier.Attempt, probe bool) (kept []carrier.Attempt, probeBudget int, err error) {
	own := r.ownCountry()
	dropped := false
	for _, at := range attempts {
		if at.Kind != carrier.AttemptCarrier || at.Addr == nil {
			kept = append(kept, at)
			continue
		}
		dest := r.rulesNow().Classify(own, r.addrCountry(at.Addr))
		dec := r.decide(own, dest)
		switch {
		case !dec.Direct:
			if probe && dec.Probe > 0 && !routepolicy.IsUDP(at.Suite) {
				kept = append(kept, at)
				if probeBudget == 0 || dec.Probe < probeBudget {
					probeBudget = dec.Probe
				}
				continue
			}
			dropped = true
		case !dec.AllowsSuite(at.Suite):
			dropped = true
		default:
			kept = append(kept, at)
		}
	}
	if len(kept) == 0 && dropped {
		if card == nil { // a bootstrap address
			return nil, 0, errPolicyBlocked
		}
		return nil, 0, fmt.Errorf("%w: %s", errPolicyBlocked, DeviceID(card.DeviceID))
	}
	return kept, probeBudget, nil
}

// udpAllowedTo reports whether the country policy lets UDP go to ip; an unknown address counts as a
// foreign one (the strictest reading). Hole punching is the one UDP use that begins in a relayed
// session, so it asks here.
func (r *Runtime) udpAllowedTo(ip netip.Addr) bool {
	own := r.directCountry()
	dest := routepolicy.DestForeign
	if ip.IsValid() {
		if c, ok := r.Country(ip.Unmap()); ok {
			dest = r.rulesNow().Classify(own, c)
		}
	}
	return r.decide(own, dest).UDP
}

// errProbeBudget ends a probe connection that used its byte budget.
var errProbeBudget = errors.New("node: probe budget used")

// budgetConn closes a connection when more than its budget of bytes (both directions) has moved.
type budgetConn struct {
	net.Conn
	left atomic.Int64
}

func (c *budgetConn) take(n int) (int, error) {
	for {
		left := c.left.Load()
		if left <= 0 {
			_ = c.Conn.Close()
			return 0, errProbeBudget
		}
		take := int64(n)
		if take > left {
			take = left
		}
		if c.left.CompareAndSwap(left, left-take) {
			return int(take), nil
		}
	}
}

func (c *budgetConn) Write(p []byte) (int, error) {
	n, err := c.take(len(p))
	if err != nil {
		return 0, err
	}
	w, err := c.Conn.Write(p[:n])
	if err == nil && n < len(p) {
		_ = c.Conn.Close()
		return w, errProbeBudget
	}
	return w, err
}

func (c *budgetConn) Read(p []byte) (int, error) {
	n, err := c.take(len(p))
	if err != nil {
		return 0, err
	}
	r, err := c.Conn.Read(p[:n])
	if r < n {
		c.left.Add(int64(n - r)) // the budget counts the bytes that moved, not the size of the caller's buffer
	}
	return r, err
}

// probeDialContext wraps the node's socket opener with a byte budget.
func (r *Runtime) probeDialContext(budget int) func(context.Context, string, string) (net.Conn, error) {
	base := r.cfg.DialContext
	if base == nil {
		base = (&net.Dialer{}).DialContext
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		c, err := base(ctx, network, address)
		if err != nil {
			return nil, err
		}
		b := &budgetConn{Conn: c}
		b.left.Store(int64(budget))
		return b, nil
	}
}

// entryFilter returns the predicate a first hop must satisfy under the row, or nil when any relay
// will do. An entry sits in the client's own country and, on a network that needs one, inside a
// verified range of the rules (H14).
func (r *Runtime) entryFilter(dec routepolicy.Decision, own string) func(*objects.Card) bool {
	if !dec.EntryInCountry {
		return nil
	}
	net := r.NetClass()
	return func(c *objects.Card) bool {
		if c == nil {
			return false
		}
		for _, a := range c.Addrs() {
			ip, err := netip.ParseAddr(a.GetHost())
			if err != nil {
				continue
			}
			cls := r.rulesNow().Classify(own, r.addrCountry(a))
			if (cls == routepolicy.DestDomestic || (dec.EntryNeighbor && cls == routepolicy.DestNeighbor)) &&
				r.rulesNow().EntryAllowed(own, net, ip) {
				return true
			}
		}
		return false
	}
}

// noEntry reports to the application that the policy needs an entry node in the own country and
// returns the error for the caller: unsupported when the rules verify no range at all.
func (r *Runtime) noEntry() error {
	err := ErrNoDomesticEntry
	msg := "Нет входа в своей стране: из этой сети прямое соединение с зарубежными узлами " +
		"недоступно, нужен домашний вход."
	if r.frozen() {
		msg = "Сеть замораживает соединения с зарубежными узлами после нескольких килобайт: " +
			"нужен вход в своей стране или в соседней, подходящего входа нет."
	}
	if !r.rulesNow().HasVerifiedEntries() {
		err = ErrRouteUnsupported
		msg = "Версия 2.0 не поддерживает эту сеть: нет проверенного входа в своей стране."
	}
	r.events.Emit(Event{Kind: EventNoDomesticEntry, Message: msg, At: time.Now(), Err: err})
	return err
}

// rulesNow is the active country policy table. Tables are immutable once parsed and swapped whole.
func (r *Runtime) rulesNow() *routepolicy.Rules { return r.rules.Load() }

// RouteRules returns the active country policy table (SURV-8).
func (r *Runtime) RouteRules() *routepolicy.Rules { return r.rulesNow() }

// ErrRouteRules reports a rules file from a manifest that the node did not take.
var ErrRouteRules = errors.New("node: route rules not applied")

// offerRouteRules applies a rules file that came in a release manifest (SURV-8). The file must
// verify under Config.RouteRulesKey (a second key, besides the manifest's own signatures), not be
// expired, not be older than the active table, and fit the bound. Whatever fails, the active table
// stays: the last accepted file, or the built-in one.
func (r *Runtime) offerRouteRules(raw []byte) error {
	if len(r.cfg.RouteRulesKey) == 0 {
		return fmt.Errorf("%w: no rules key", ErrRouteRules)
	}
	r.rulesMu.Lock()
	defer r.rulesMu.Unlock()
	rules, err := routepolicy.ParseManifest(raw, r.cfg.RouteRulesKey, r.rulesNow().Seq, r.clock.Now)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRouteRules, err)
	}
	r.rules.Store(rules)
	return nil
}

// onRouteRules is the release manager's hand-over. A refusal is logged by its class only.
func (r *Runtime) onRouteRules(raw []byte) {
	if err := r.offerRouteRules(raw); err != nil {
		r.log.Debug("node: route rules from the manifest not applied", "err", err)
	}
}
