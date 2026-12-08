package carrier

import (
	"net/netip"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/geoip"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// The plan of an invitation card that names noise3 on one address, with the offline GeoIP database
// the app has. The initiator's own address is public (8.8.8.8) unless a case says otherwise.
func planOf(t *testing.T, host string, self ...string) []Attempt {
	t.Helper()
	ip := netip.MustParseAddr(host)
	card := planCard(objects.RoleUser, 0, objects.ScopeInvite, planAddr(t, objects.SuiteNoise3, ip, 4433, ""))
	if len(self) == 0 {
		self = []string{"8.8.8.8"}
	}
	var mine []netip.Addr
	for _, s := range self {
		mine = append(mine, netip.MustParseAddr(s))
	}
	return Plan(card, LocalInfo{Addrs: mine, CountryOf: geoip.CountryOf})
}

func isDirectNoise3(p []Attempt) bool {
	return len(p) == 1 && p[0].Kind == AttemptCarrier && p[0].Suite == objects.SuiteNoise3
}

func isRelayOnly(p []Attempt) bool { return len(p) == 1 && p[0].Kind == AttemptRelay }

// An address that does not leave the machine or the local network crosses no border: noise3 is
// dialed (LOCAL-INVITE-1b).
func TestNoise3OnAnAddressOfTheOwnNetworkIsDialed(t *testing.T) {
	for _, h := range []string{
		"127.0.0.1", "127.9.9.9", "::1", // loopback
		"10.0.0.2", "172.16.0.9", "172.31.255.1", "192.168.1.5", // RFC 1918
		"fd00::5", "fc00::1", // ULA
		"169.254.3.4", "fe80::1", // link-local
	} {
		if p := planOf(t, h); !isDirectNoise3(p) {
			t.Errorf("%s: plan %v, want one noise3 attempt", h, p)
		}
	}
}

// What stays under the rule of the border: a public address of another country, an address the
// database does not know, CGNAT and the public block of Radmin (26/8), also private-looking
// neighbours that are not private.
func TestNoise3OnAnAddressAcrossTheBorderIsNotDialed(t *testing.T) {
	for _, h := range []string{
		"1.1.1.1",                       // public, another country than 8.8.8.8's
		"100.64.0.1", "100.127.255.254", // CGNAT 100.64/10
		"26.1.2.3", // Radmin VPN
		"172.32.0.1", "172.15.0.1", "192.169.0.1", "11.0.0.1", "169.255.0.1", "128.0.0.1",
	} {
		// the initiator is in Germany; none of these is
		if p := planOf(t, h, "5.9.0.1"); !isRelayOnly(p) {
			t.Errorf("%s: plan %v, want the relay only", h, p)
		}
	}
}

// The rule looks at the destination, not at the initiator: a node whose own address is private
// gets no "same country" for a public address of another country, and a public initiator gets none
// for a public destination it does not share a country with.
func TestTheOwnPrivateAddressDoesNotMakeAPublicDestinationLocal(t *testing.T) {
	for _, self := range [][]string{{"192.168.1.5"}, {"10.0.0.2", "127.0.0.1"}, {"fd00::5"}, {"169.254.1.1"}} {
		if p := planOf(t, "1.1.1.1", self...); !isRelayOnly(p) {
			t.Errorf("self %v, destination 1.1.1.1: plan %v, want the relay only", self, p)
		}
	}
	// and the pair private-initiator and private-destination dials (both on the network)
	if p := planOf(t, "192.168.1.9", "192.168.1.5"); !isDirectNoise3(p) {
		t.Errorf("both private: plan %v, want one noise3 attempt", p)
	}
}

// A domestic-only card keeps its meaning: an address of the own network is not across the border.
func TestDomesticOnlyCardOnAnAddressOfTheOwnNetworkIsDialed(t *testing.T) {
	card := planCard(objects.RoleUser, objects.FlagDomesticOnly, objects.ScopeInvite,
		planAddr(t, objects.SuiteNoise3, netip.MustParseAddr("192.168.1.9"), 4433, ""))
	p := Plan(card, LocalInfo{Addrs: []netip.Addr{netip.MustParseAddr("8.8.8.8")}, CountryOf: geoip.CountryOf})
	if !isDirectNoise3(p) {
		t.Errorf("plan %v, want one noise3 attempt", p)
	}
}

// The user who chose "no country" still reaches a node of the own network, and still has every
// public responder across the border.
func TestOwnNetworkIsDialedAlsoWhenTheUserChoseNoCountry(t *testing.T) {
	mk := func(host string) []Attempt {
		card := planCard(objects.RoleUser, 0, objects.ScopeInvite, planAddr(t, objects.SuiteNoise3, netip.MustParseAddr(host), 4433, ""))
		return Plan(card, LocalInfo{Addrs: []netip.Addr{netip.MustParseAddr("8.8.8.8")}, CountryOf: geoip.CountryOf, CountryUnknown: true})
	}
	if p := mk("192.168.1.9"); !isDirectNoise3(p) {
		t.Errorf("own network: plan %v, want one noise3 attempt", p)
	}
	if p := mk("8.8.4.4"); !isRelayOnly(p) {
		t.Errorf("public: plan %v, want the relay only", p)
	}
}
