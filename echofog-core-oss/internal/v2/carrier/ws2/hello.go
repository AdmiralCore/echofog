package ws2

import (
	"slices"
	"strings"

	utls "github.com/refraction-networking/utls"

	"github.com/echofog/echofog-core/internal/v2/carrier/reality2/chromehello"
)

// The outer hello of the WebSocket carrier is one Chrome ClientHello with one deliberate change:
// ALPN is narrowed to http/1.1, because the upgrade runs over HTTP/1.1 and the gorilla/websocket
// client cannot use the RFC 8441 extended CONNECT over h2. Chrome offers http/1.1 too, so the list
// stays a subset of the reference (docs/protocol/v2/chrome-fingerprint.md).
const ws2ALPN = "http/1.1"

// fallbackChromeMajor is the version of utls.HelloChrome_Auto, used when a caller passes a custom
// ClientHelloID without a version string. It must follow the preset, not the reference capture:
// the User-Agent describes the hello that is actually sent.
const fallbackChromeMajor = "133"

const (
	userAgentPrefix = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/"
	userAgentSuffix = ".0.0.0 Safari/537.36"
)

// userAgentFor returns the reduced User-Agent of the Chrome version whose hello the dialer sends.
// A literal version is a contradiction with the hello next to it: a passive observer reads both.
func userAgentFor(hello utls.ClientHelloID) string {
	major := hello.Version
	if i := strings.IndexByte(major, '.'); i >= 0 {
		major = major[:i]
	}
	if major == "" {
		major = fallbackChromeMajor
	}
	return userAgentPrefix + major + userAgentSuffix
}

// outerHelloSpec is the ClientHello the dialer actually applies: Chrome's WebSocket hello for the
// default, or else the configured preset with ALPN
// and ALPS narrowed to the protocols the upgrade can use. Both extensions of one hello are set in
// one place, so the dialer and the reference test cannot drift apart (SURV-1, Н3).
func outerHelloSpec(cfg DialerConfig) (utls.ClientHelloSpec, error) {
	if cfg.Hello == chromehello.ID {
		// Chrome's own WebSocket hello: ALPN http/1.1 and no ALPS at all, from a capture (SURV-6a')
		return chromehello.WSSpec(), nil
	}
	spec, err := utls.UTLSIdToSpec(cfg.Hello)
	if err != nil {
		return utls.ClientHelloSpec{}, err
	}
	alpn := []string{ws2ALPN}
	for _, ext := range spec.Extensions {
		switch e := ext.(type) {
		case *utls.ALPNExtension:
			e.AlpnProtocols = slices.Clone(alpn)
		case *utls.ApplicationSettingsExtension:
			e.SupportedProtocols = slices.Clone(alpn)
		case *utls.ApplicationSettingsExtensionNew:
			e.SupportedProtocols = slices.Clone(alpn)
		}
	}
	return spec, nil
}
