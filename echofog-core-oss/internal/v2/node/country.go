package node

import "strings"

// CountrySource says where the client's own country came from (T6.4c).
type CountrySource string

const (
	CountryUnknown CountrySource = "unknown" // not decided: the unknown row of the policy applies
	CountryAuto    CountrySource = "auto"    // GeoIP of the public address two networks agree on, or of the address a listening node advertises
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
// setting, then what the node finds by itself (AutoCountry). Without any of them it is
// ("", CountryUnknown).
func (r *Runtime) OwnCountry() (string, CountrySource) {
	r.countryMu.Lock()
	user, off := r.countryUser, r.countryOff
	r.countryMu.Unlock()
	if off {
		return "", CountryUnknown
	}
	if user != "" {
		return user, CountrySet
	}
	return r.AutoCountry()
}

// AutoCountry is the country the node finds by itself, whatever the user chose: the GeoIP of the
// confirmed public address, of the advertised address of a server, or the platform hint. The
// settings card shows it beside the choice, so that "not determined" is not hidden behind a choice.
//
// The sources, by priority: the GeoIP of the public address that two networks agree on (OBSERVED_ADDR,
// wire.md §7.2); the GeoIP of the addresses this node advertises, which only a node with a
// listener has (a client has none, and a private address names no country); the platform hint.
// Without any of them it is ("", CountryUnknown).
func (r *Runtime) AutoCountry() (string, CountrySource) {
	r.countryMu.Lock()
	hint := r.countryHint
	r.countryMu.Unlock()
	if ip, ok := r.PublicAddr(); ok {
		if c, ok := r.Country(ip.Unmap()); ok && c != "" {
			return c, CountryAuto
		}
	}
	for _, a := range r.planInfo().Addrs {
		if c, ok := r.Country(a.Unmap()); ok && c != "" {
			return c, CountryAuto
		}
	}
	if hint != "" {
		return hint, CountryHint
	}
	return "", CountryUnknown
}

// ownCountry is the country the policy decides by; "" selects the unknown row.
func (r *Runtime) ownCountry() string {
	cc, _ := r.OwnCountry()
	return cc
}

// noteCountry tells the application when the country the policy uses has changed.
func (r *Runtime) noteCountry() {
	cc, src := r.OwnCountry()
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
	r.events.Emit(Event{Kind: EventCountryChanged, Message: msg, At: r.clock.Now(), Country: cc, CountrySource: src})
}
