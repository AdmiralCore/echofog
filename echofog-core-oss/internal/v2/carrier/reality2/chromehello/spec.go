package chromehello

import (
	"crypto/rand"
	"encoding/binary"

	utls "github.com/refraction-networking/utls"
)

// Signature schemes the uTLS constants do not name: the ML-DSA family (FIPS 204) Chrome 157 offers.
const (
	mldsa44 utls.SignatureScheme = 0x0904
	mldsa65 utls.SignatureScheme = 0x0905
	mldsa87 utls.SignatureScheme = 0x0906
)

// extTrustAnchors is the trust_anchors extension (trust anchor identifiers) Chrome 157 sends.
const extTrustAnchors = 0xca34

// trustAnchorsBody is the body of the trust_anchors extension: a 2-byte list length and entries of
// one length byte and that many bytes, 186 bytes in all (the length the snapshot records; its
// content is not recorded, so a fixed list of the same structure stands for it, the same on every
// connection as Chrome's list is for one version). Eight entries of 22 bytes: relative object
// identifiers in the form the identifiers use.
var trustAnchorsBody = func() []byte {
	b := make([]byte, 2, 186)
	for i := byte(0); i < 8; i++ {
		b = append(b, 22)
		// 0x81.. arcs: a stable, ASCII-free pattern of the identifier shape (arc, arc, ...)
		for j := byte(0); j < 22; j++ {
			b = append(b, 0x80|(i*31+j*7+3)&0x7f)
			if j%3 == 2 || j == 21 {
				b[len(b)-1] &= 0x7f // arc ends here
			}
		}
	}
	binary.BigEndian.PutUint16(b, uint16(len(b)-2))
	return b
}()

// greaseSigAlg draws a GREASE value (RFC 8701: 0x?a?a) the way a browser draws one per connection.
func greaseSigAlg() utls.SignatureScheme {
	var b [1]byte
	_, _ = rand.Read(b[:])
	n := uint16(b[0]&0x0f)<<4 | 0x0a
	return utls.SignatureScheme(n<<8 | n)
}

// TCPSpec is the Chrome TCP ClientHello (TLS 1.3, h2 and http/1.1), field by field from
// chromefp/testdata/chrome-<Major>.*-tcp.json:
//
//	ciphers     GREASE, 1301 1302 1303, c02b c02f c02c c030, cca9 cca8, c013 c014, 009c 009d, 002f 0035
//	groups      GREASE, X25519MLKEM768 (0x11ec), X25519, P-256, P-384
//	sig_algs    GREASE, ML-DSA 0904 0905 0906, 0403 0804 0401 0503 0805 0501 0806 0601   (26-byte body)
//	versions    GREASE, 1.3, 1.2
//	key shares  GREASE (1 byte), X25519MLKEM768, X25519
//	ALPN h2, http/1.1; ALPS (0x44cd) h2; certificate compression brotli; renegotiation_info;
//	trust_anchors (0xca34, 186 bytes); ECH in the GREASE form; GREASE extensions first and last.
//
// Each call draws its GREASE values and permutes the extensions (GREASE first and last stay in
// place), as Chrome does per connection.
func TCPSpec() utls.ClientHelloSpec {
	return utls.ClientHelloSpec{
		CipherSuites: []uint16{
			utls.GREASE_PLACEHOLDER,
			utls.TLS_AES_128_GCM_SHA256,
			utls.TLS_AES_256_GCM_SHA384,
			utls.TLS_CHACHA20_POLY1305_SHA256,
			utls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
			utls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
			utls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
			utls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
			utls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305,
			utls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305,
			utls.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA,
			utls.TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA,
			utls.TLS_RSA_WITH_AES_128_GCM_SHA256,
			utls.TLS_RSA_WITH_AES_256_GCM_SHA384,
			utls.TLS_RSA_WITH_AES_128_CBC_SHA,
			utls.TLS_RSA_WITH_AES_256_CBC_SHA,
		},
		CompressionMethods: []byte{0x00},
		Extensions: utls.ShuffleChromeTLSExtensions([]utls.TLSExtension{
			&utls.UtlsGREASEExtension{},
			&utls.SNIExtension{},
			&utls.ExtendedMasterSecretExtension{},
			&utls.RenegotiationInfoExtension{Renegotiation: utls.RenegotiateOnceAsClient},
			&utls.SupportedCurvesExtension{Curves: []utls.CurveID{
				utls.GREASE_PLACEHOLDER,
				utls.X25519MLKEM768,
				utls.X25519,
				utls.CurveP256,
				utls.CurveP384,
			}},
			&utls.SupportedPointsExtension{SupportedPoints: []byte{0x00}},
			&utls.SessionTicketExtension{},
			&utls.ALPNExtension{AlpnProtocols: []string{"h2", "http/1.1"}},
			&utls.StatusRequestExtension{},
			&utls.SignatureAlgorithmsExtension{SupportedSignatureAlgorithms: []utls.SignatureScheme{
				greaseSigAlg(),
				mldsa44, mldsa65, mldsa87,
				utls.ECDSAWithP256AndSHA256,
				utls.PSSWithSHA256,
				utls.PKCS1WithSHA256,
				utls.ECDSAWithP384AndSHA384,
				utls.PSSWithSHA384,
				utls.PKCS1WithSHA384,
				utls.PSSWithSHA512,
				utls.PKCS1WithSHA512,
			}},
			&utls.SCTExtension{},
			&utls.KeyShareExtension{KeyShares: []utls.KeyShare{
				{Group: utls.CurveID(utls.GREASE_PLACEHOLDER), Data: []byte{0}},
				{Group: utls.X25519MLKEM768},
				{Group: utls.X25519},
			}},
			&utls.PSKKeyExchangeModesExtension{Modes: []uint8{utls.PskModeDHE}},
			&utls.SupportedVersionsExtension{Versions: []uint16{
				utls.GREASE_PLACEHOLDER,
				utls.VersionTLS13,
				utls.VersionTLS12,
			}},
			&utls.UtlsCompressCertExtension{Algorithms: []utls.CertCompressionAlgo{utls.CertCompressionBrotli}},
			&utls.ApplicationSettingsExtensionNew{SupportedProtocols: []string{"h2"}},
			&utls.GenericExtension{Id: extTrustAnchors, Data: append([]byte(nil), trustAnchorsBody...)},
			utls.BoringGREASEECH(),
			&utls.UtlsGREASEExtension{},
		}),
	}
}

// WSSpec is the hello of the socket a browser opens for a WebSocket (stub).
func WSSpec() utls.ClientHelloSpec { return TCPSpec() }
