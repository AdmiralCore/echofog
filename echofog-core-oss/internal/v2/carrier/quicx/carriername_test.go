package quicx

import (
	"crypto/tls"
	"testing"

	quic "github.com/apernet/quic-go"

	"github.com/echofog/echofog-core/internal/v2/mux"
)

func wantCarrierNames(t *testing.T, name string, ends ...mux.Carrier) {
	t.Helper()
	for _, c := range ends {
		if got := mux.CarrierNameOf(c); got != name {
			t.Fatalf("carrier named %q, want %q", got, name)
		}
	}
}

func TestQUICCarriersAreNamed(t *testing.T) {
	clientTLS, serverTLS, conf := noise3Pair(t)
	c, s := dialPair(t, clientTLS, serverTLS, conf.Clone(), conf.Clone())
	wantCarrierNames(t, "noise3", WrapNoise3(c, true), WrapNoise3(s, false))
	clientTLS, serverTLS = Reality2TLSConfig(tls.X25519, testServerCert(t))
	clientTLS.ServerName = "cover.example"
	c, s = dialPair(t, clientTLS, serverTLS, Reality2QUICConfig(), &quic.Config{EnableDatagrams: true})
	wantCarrierNames(t, "reality2-quic", Wrap(c, true), Wrap(s, false))
}
