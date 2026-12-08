package carrier

import (
	"errors"
	"net/netip"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/objects"
)

// JOIN-POLICY-SPEC-1 (draft docs/protocol/v2/drafts/join-policy.md). The initiator's own country of
// wire.md §1 rule 3 reaches D21; the user's "do not specify" makes every responder a border; an
// empty plan caused by the border is a named refusal.

func suites(atts []Attempt) []uint32 {
	var out []uint32
	for _, a := range atts {
		if a.Kind == AttemptCarrier {
			out = append(out, a.Suite)
		}
	}
	return out
}

func hasSuite(atts []Attempt, s uint32) bool {
	for _, a := range atts {
		if a.Kind == AttemptCarrier && a.Suite == s {
			return true
		}
	}
	return false
}

// §2.1: the user's setting is positive knowledge of the initiator's own country (wire.md §1 rule 3)
// even when no public address of the initiator is known (a desktop behind NAT, the pilot case).
func TestPlanUsesTheOwnCountrySetting(t *testing.T) {
	card := planCard(objects.RoleUser, 0, objects.ScopeInvite,
		planAddr(t, objects.SuiteNoise3, ipSame, 8443, ""))
	info := LocalInfo{CountryOf: globalGeo(), OwnCountry: "RU"} // no Addrs at all
	if got := Plan(card, info); !hasSuite(got, objects.SuiteNoise3) {
		t.Fatalf("plan %v: own country RU set, responder RU by GeoIP, want noise3", suites(got))
	}
}

// §2.1: the setting outranks the GeoIP of the initiator's own addresses: a user who says "DE" is
// across the border from an RU responder although the local address maps to RU.
func TestPlanOwnCountryOutranksAddrGeoIP(t *testing.T) {
	card := planCard(objects.RoleUser, 0, objects.ScopePeer,
		planAddr(t, objects.SuiteNoise3, ipSame, 8443, ""))
	info := ruInfo()
	info.OwnCountry = "DE"
	got := Plan(card, info)
	if hasSuite(got, objects.SuiteNoise3) {
		t.Fatalf("plan %v: own country DE, responder RU: noise3 across a border", suites(got))
	}
	if len(got) != 1 || got[0].Kind != AttemptRelay {
		t.Fatalf("plan %v, want the relay attempt only", got)
	}
}

// §2.1: "do not specify" is the strictest reading: every responder is across a border, even when
// the local address and the responder map to one country.
func TestPlanCountryUnknownIsABorderEverywhere(t *testing.T) {
	card := planCard(objects.RoleUser, 0, objects.ScopePeer,
		planAddr(t, objects.SuiteNoise3, ipSame, 8443, ""),
		planAddr(t, objects.SuiteReality2TCP, ipSame, 443, "cover.example"))
	info := ruInfo()
	info.CountryUnknown = true
	got := Plan(card, info)
	if hasSuite(got, objects.SuiteNoise3) {
		t.Fatalf("plan %v: the user chose no country, noise3 must stay out", suites(got))
	}
	if !hasSuite(got, objects.SuiteReality2TCP) {
		t.Fatalf("plan %v: the camouflaged suite stays usable", suites(got))
	}
}

// §2.1: a country unknown to the database stays a border even with the setting: the responder's
// country comes from the offline database only, never from the setting.
func TestPlanOwnCountryDoesNotGuessTheResponder(t *testing.T) {
	unknown := netip.MustParseAddr("192.0.2.99") // not in globalGeo
	card := planCard(objects.RoleUser, 0, objects.ScopePeer,
		planAddr(t, objects.SuiteNoise3, unknown, 8443, ""))
	got := Plan(card, LocalInfo{CountryOf: globalGeo(), OwnCountry: "RU"})
	if hasSuite(got, objects.SuiteNoise3) {
		t.Fatalf("plan %v: responder country unknown, noise3 across a border", suites(got))
	}
}

// §1: the server rule and domestic-only are untouched by the own country: an RU user with the
// setting "RU" still never dials an RU-unknown server over noise3 (guard, green today).
func TestPlanServerAcrossBorderStaysCamouflagedWithSetting(t *testing.T) {
	card := planCard(objects.RoleServer, 0, objects.ScopeInvite,
		planAddr(t, objects.SuiteNoise3, ipBorder, 8443, ""))
	got := Plan(card, LocalInfo{CountryOf: globalGeo(), OwnCountry: "RU"})
	if hasSuite(got, objects.SuiteNoise3) {
		t.Fatalf("plan %v: a DE server over noise3 from RU", suites(got))
	}
}

// §1: the named refusal. A card whose only direct suite is noise3 across a border gives
// ErrBorderNoCamouflage (which is still ErrNeedRelay); a card whose noise3 address is unusable for
// another reason gives plain ErrNeedRelay; a plan with a carrier gives nil.
func TestRefusalNamesTheBorder(t *testing.T) {
	border := planCard(objects.RoleUser, 0, objects.ScopeInvite,
		planAddr(t, objects.SuiteNoise3, ipBorder, 8443, ""))
	err := Refusal(border, ruInfo())
	if !errors.Is(err, ErrBorderNoCamouflage) {
		t.Fatalf("noise3-only card across a border: %v, want ErrBorderNoCamouflage", err)
	}
	if !errors.Is(err, ErrNeedRelay) {
		t.Fatalf("%v must still be ErrNeedRelay: the relay stays the fallback", err)
	}

	public := planCard(objects.RoleUser, 0, objects.ScopePublic, // noise3 never in a public card
		planAddr(t, objects.SuiteNoise3, ipSame, 8443, ""))
	err = Refusal(public, ruInfo())
	if !errors.Is(err, ErrNeedRelay) || errors.Is(err, ErrBorderNoCamouflage) {
		t.Fatalf("noise3 in a public card: %v, want ErrNeedRelay and not the border refusal", err)
	}

	domestic := planCard(objects.RoleUser, objects.FlagDomesticOnly, objects.ScopeInvite,
		planAddr(t, objects.SuiteReality2TCP, ipBorder, 443, "cover.example"))
	if err := Refusal(domestic, ruInfo()); !errors.Is(err, ErrBorderNoCamouflage) {
		t.Fatalf("domestic-only card across a border: %v, want the border refusal", err)
	}

	udp := planCard(objects.RoleUser, 0, objects.ScopeInvite,
		planAddr(t, objects.SuiteReality2QUIC, ipBorder, 443, "cover.example"))
	blocked := ruInfo()
	blocked.UDPBlocked = true
	if err := Refusal(udp, blocked); !errors.Is(err, ErrNeedRelay) || errors.Is(err, ErrBorderNoCamouflage) {
		t.Fatalf("UDP suite on a udp=blocked network: %v, want ErrNeedRelay and not the border refusal", err)
	}

	ok := planCard(objects.RoleUser, 0, objects.ScopeInvite,
		planAddr(t, objects.SuiteReality2QUIC, ipBorder, 443, "cover.example"))
	if err := Refusal(ok, ruInfo()); err != nil {
		t.Fatalf("camouflaged suite across a border: %v, want nil", err)
	}
}
