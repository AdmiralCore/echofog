package node

import "strings"

// CountrySource says where the client's own country came from (T6.4c).
type CountrySource string

const (
	CountryUnknown CountrySource = "unknown" // not decided: the unknown row of the policy applies
	CountryAuto    CountrySource = "auto"    // GeoIP of a confirmed or local public address
	CountrySet     CountrySource = "set"     // the user's setting
	CountryHint    CountrySource = "hint"    // a platform hint (Android networkCountryIso)
)

// normCountry accepts a two-letter code and returns it in upper case; anything else is "".
func normCountry(cc string) string {
	cc = strings.ToUpper(strings.TrimSpace(cc))
	if len(cc) != 2 || cc[0] < 'A' || cc[0] > 'Z' || cc[1] < 'A' || cc[1] > 'Z' {
		return ""
	}
	return cc
}

// CountryNone is the user's choice "do not specify a country": the policy uses the unknown row
// whatever GeoIP or a platform hint says. Any other value that is not a two-letter code means
// automatic.
const CountryNone = "none"

// SetCountry sets the user's country; "" (or anything that is not a two-letter code) means
// automatic, CountryNone means "do not specify it". It outranks every other source. New paths
// follow the new row; live sessions stay.
func (r *Runtime) SetCountry(cc string) {
	choice := strings.ToLower(strings.TrimSpace(cc))
	off := choice == CountryNone
	r.countryMu.Lock()
	r.countryOff = off
	r.countryUser = normCountry(choice)
	r.countryMu.Unlock()
	r.noteCountry()
}

// SetCountryHint sets the platform's hint of the country (Android networkCountryIso); "" clears
// it. It ranks below GeoIP. The time zone and the language of the system are no source at all.
func (r *Runtime) SetCountryHint(cc string) {
	r.countryMu.Lock()
	r.countryHint = normCountry(cc)
	r.countryMu.Unlock()
	r.noteCountry()
}

// OwnCountry returns the client's own country and where it came from, by priority: the user's
// setting, the GeoIP of the confirmed public address (OBSERVED_ADDR, wire.md §7.2) or of a public
// local address, the platform hint. Without any of them it is ("", CountryUnknown).
func (r *Runtime) OwnCountry() (string, CountrySource) {
	r.countryMu.Lock()
	user, hint, off := r.countryUser, r.countryHint, r.countryOff
	r.countryMu.Unlock()
	if off {
		return "", CountryUnknown
	}
	if user != "" {
		return user, CountrySet
	}
	if ip, ok := r.PublicAddr(); ok {
		if c, ok := r.Country(ip.Unmap()); ok && c != "" {
			return c, CountryAuto
		}
	}
	for _, a := range r.localAddrList() {
		if c, ok := r.Country(a.Unmap()); ok && c != "" {
			return c, CountryAuto
		}
	}
	if hint != "" {
		return hint, CountryHint
	}
	return "", CountryUnknown
}

// SuggestedCountry is the GeoIP country of the public address that the peers' OBSERVED_ADDR
// reports lead with when the observer has not confirmed it yet (fewer than two networks agree).
// It is a suggestion for the user to confirm with SetCountry, never a source of OwnCountry: one
// peer must not be able to move the client to a looser row (draft join-policy.md §2.3).
func (r *Runtime) SuggestedCountry() (string, bool) {
	if r.countryNone() {
		return "", false // the user chose not to specify a country: no nagging
	}
	if _, src := r.OwnCountry(); src != CountryUnknown {
		return "", false // a country is decided already
	}
	ip, ok := r.observer.Lead()
	if !ok {
		return "", false
	}
	cc, ok := r.Country(ip.Unmap())
	if !ok || cc == "" {
		return "", false
	}
	return cc, true
}

// countryNone says the user chose "do not specify a country".
func (r *Runtime) countryNone() bool {
	r.countryMu.Lock()
	defer r.countryMu.Unlock()
	return r.countryOff
}

// ownCountry is the country the policy decides by; "" selects the unknown row.
func (r *Runtime) ownCountry() string {
	cc, _ := r.OwnCountry()
	return cc
}

// noteCountry tells the application when the country the policy uses has changed.
func (r *Runtime) noteCountry() {
	cc, _ := r.OwnCountry()
	r.countryMu.Lock()
	changed := cc != r.countryLast
	r.countryLast = cc
	r.countryMu.Unlock()
	if !changed {
		return
	}
	msg := "country decided"
	if cc == "" {
		msg = "country is not known"
	}
	r.events.Emit(Event{Kind: EventCountryChanged, Message: msg, At: r.clock.Now()})
}
