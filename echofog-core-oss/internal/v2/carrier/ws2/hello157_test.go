package ws2

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"testing"
	"time"

	utls "github.com/refraction-networking/utls"

	"github.com/echofog/echofog-core/internal/v2/carrier/reality2/chromefp"
)

// TestWS2HelloIsTheWebSocketSnapshot (SURV-6a' return, D-1): the outer hello of ws2 is the newest
// stored Chrome hello of a WebSocket socket field by field, JA4 included: ALPN http/1.1 and no ALPS
// extension at all. Nothing is skipped and no list is read.
func TestWS2HelloIsTheWebSocketSnapshot(t *testing.T) {
	ref := newestWSReference(t)
	b, err := os.ReadFile("../reality2/chromefp/testdata/chrome-" + ref.Chrome + "-ws.json")
	if err != nil {
		t.Fatal(err)
	}
	var want chromefp.Sample
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		d := NewDialer(DialerConfig{})
		spec, err := outerHelloSpec(d.cfg)
		if err != nil {
			t.Fatal(err)
		}
		got := ws2HelloOf(t, spec)
		got.Transport = "ws"
		for _, line := range chromefp.Compare(&want, got) {
			t.Errorf("ws2 hello differs from Chrome %s: %s", ref.Chrome, line)
		}
		if len(got.ALPS) != 0 {
			t.Fatalf("ws2 hello carries ALPS %v; Chrome sends none on a WebSocket socket", got.ALPS)
		}
	}
}

func ws2HelloOf(t *testing.T, spec utls.ClientHelloSpec) *chromefp.Sample {
	t.Helper()
	cli, srv := net.Pipe()
	defer cli.Close()
	defer srv.Close()
	uc := utls.UClient(cli, &utls.Config{ServerName: "chrome-sample.test", InsecureSkipVerify: true}, utls.HelloCustom)
	if err := uc.ApplyPreset(&spec); err != nil {
		t.Fatal(err)
	}
	go func() { _ = uc.Handshake() }()
	_ = srv.SetReadDeadline(time.Now().Add(5 * time.Second))
	hdr := make([]byte, 5)
	if _, err := io.ReadFull(srv, hdr); err != nil {
		t.Fatal(err)
	}
	body := make([]byte, binary.BigEndian.Uint16(hdr[3:]))
	if _, err := io.ReadFull(srv, body); err != nil {
		t.Fatal(err)
	}
	s, err := chromefp.Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	s.Source = "ours"
	return s
}
