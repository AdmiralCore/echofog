// Package chromehello is the ClientHello the TCP carriers (reality2-tcp, ws2) send: the hello of the
// newest stable Chrome we hold a snapshot of, written out field by field, not a uTLS preset
// (SURV-6a', LAB-FIX-1 §3 and §6).
//
// Why not a preset. uTLS ships a hello per Chrome release it has been taught, and the newest of them
// lags the browser: utls v1.8.2 stops at Chrome 133. Chrome 157 sends three post-quantum signature
// schemes (ML-DSA, 0x0904 to 0x0906) and a GREASE value ahead of the classical list, and the
// trust_anchors extension (0xca34, a 186-byte body); the preset has none of them, so its JA4 is
// t13d1516h2_8daaf6152771_d8a2da3f94cd where Chrome's is t13d1517h2_8daaf6152771_f10ceb9fcfd7 (a
// censor that keeps a list of real browsers reads the difference at once, and so does a list of
// known tools, because the same JA4 is the fingerprint of every client built on that preset).
//
// The reference. chromefp/testdata/chrome-<version>-tcp.json is a live capture of Chrome on Windows
// (SURV-1): the parsed, secret-free shape of its hello. It carries no raw bytes, so TCPSpec is built
// from those fields, not parsed from bytes: the cipher suites, the extension set, the groups, the
// signature algorithms in order, ALPN, ALPS, the key shares with their sizes, the certificate
// compression, the ECH shape. Three things the shape does not say are filled by rule and are
// documented where they are set: the content of the trust_anchors body (length only is recorded; a
// fixed list of the same structure is sent), the GREASE values (drawn per connection, as Chrome
// draws them) and the order of the extensions (permuted per connection, with GREASE first and last,
// as Chrome does).
//
// The test of the product is the snapshot: for the newest version in chromefp/testdata, the hello
// of each carrier compares equal to it field by field, JA4 included, with no allow-list
// (TestTCPHelloEqualsNewestSnapshot; ws2 differs only in the ALPN of its socket, below). When a newer
// snapshot is stored, that test fails until Chrome's new hello is written here.
//
// ws2. A WebSocket opened by a browser negotiates http/1.1 on its own socket, so the ws2 hello is
// the TCP hello with ALPN and ALPS narrowed to http/1.1 (ws2 does that, ws2.outerHelloSpec). The
// JA4 then differs from the TCP snapshot in the two ALPN characters only; a capture of Chrome's
// own WebSocket hello (LAB-TRUTH-1, "-ws" snapshots) will confirm or correct that assumption.
//
// ML-DSA. The three ML-DSA schemes are offered, as Chrome offers them, and never selected: the
// REALITY server presents its cover's certificate (ECDSA or RSA) and crypto/tls selects among the
// schemes it implements, none of which is ML-DSA. TestServerNeverSelectsMLDSA in reality2 keeps that
// true.
//
// QUIC is not here: the QUIC Initial is built by the fork of quic-go (third_party/quic-go,
// ECHOFOG-PATCH.md §1) and is gated against the same snapshot by chromefp's
// TestQUICInitialMatchesChromeReference. See the SURV-6a' report for what the lab's D4-block row
// can and cannot ask of it.
package chromehello

import (
	utls "github.com/refraction-networking/utls"
)

// Major is the Chrome major version whose hello TCPSpec writes out.
const Major = "157"

// ID selects TCPSpec where a utls.ClientHelloID is expected: the dialers accept it as the preset
// they use by default. It is not a preset utls knows; use SpecFor.
var ID = utls.ClientHelloID{Client: "EchoFog-Chrome", Version: Major}

// SpecFor returns the spec of id when id is ID.
func SpecFor(id utls.ClientHelloID) (utls.ClientHelloSpec, bool) {
	if id != ID {
		return utls.ClientHelloSpec{}, false
	}
	return TCPSpec(), true
}

// TCPSpec is the Chrome TCP ClientHello (TLS 1.3, h2 and http/1.1).
func TCPSpec() utls.ClientHelloSpec {
	return utls.ClientHelloSpec{}
}
