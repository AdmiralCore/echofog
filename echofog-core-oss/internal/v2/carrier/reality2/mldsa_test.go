package reality2

import (
	"crypto"
	"crypto/tls"
	"io"
	"slices"
	"sync"
	"testing"
)

// recordingSigner is the private key of the server certificate with a record of every signature it
// is asked for: the options say which scheme the handshake chose.
type recordingSigner struct {
	crypto.Signer
	mu    sync.Mutex
	calls []crypto.SignerOpts
}

func (r *recordingSigner) Sign(rd io.Reader, digest []byte, opts crypto.SignerOpts) ([]byte, error) {
	r.mu.Lock()
	r.calls = append(r.calls, opts)
	r.mu.Unlock()
	return r.Signer.Sign(rd, digest, opts)
}

// TestServerNeverSelectsMLDSA (SURV-6a'): the hello of the TCP carriers offers the ML-DSA signature
// schemes 0x0904 to 0x0906, as Chrome 157 does, and the REALITY server must never choose one: its
// certificate is the cover's (ECDSA or RSA) and a client that cannot verify an ML-DSA
// CertificateVerify would fail the handshake. The test checks both halves: the schemes are on the
// wire, and every signature the server made is a classical one (a hash is always named; ML-DSA signs
// the message itself, with no hash).
func TestServerNeverSelectsMLDSA(t *testing.T) {
	var rs *recordingSigner
	var offered []tls.SignatureScheme
	var mu sync.Mutex
	rig := newTCPRig(t, func(cfg *TCPListenerConfig) {
		own := *cfg.Cover.Cert
		rs = &recordingSigner{Signer: own.PrivateKey.(crypto.Signer)}
		own.PrivateKey = rs
		cfg.Cover.Cert = &own
		srvTLS := TCPServerTLS(cfg.Cover)
		srvTLS.GetConfigForClient = func(h *tls.ClientHelloInfo) (*tls.Config, error) {
			mu.Lock()
			offered = slices.Clone(h.SignatureSchemes)
			mu.Unlock()
			return nil, nil
		}
		cfg.ServerTLS = srvTLS
	})
	rig.pair(t)

	mu.Lock()
	defer mu.Unlock()
	for _, want := range []tls.SignatureScheme{0x0904, 0x0905, 0x0906} {
		if !slices.Contains(offered, want) {
			t.Errorf("the client hello does not offer ML-DSA scheme %#04x (offered %v)", uint16(want), offered)
		}
	}
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if len(rs.calls) == 0 {
		t.Fatal("the server signed nothing: the test saw no CertificateVerify")
	}
	for _, o := range rs.calls {
		if o.HashFunc() == 0 {
			t.Fatalf("the server made a signature with no hash (ML-DSA or Ed25519): %#v", o)
		}
	}
}
