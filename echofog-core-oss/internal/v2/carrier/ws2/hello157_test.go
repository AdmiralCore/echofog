package ws2

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	utls "github.com/refraction-networking/utls"

	"github.com/echofog/echofog-core/internal/v2/carrier/reality2/chromefp"
)

// TestWS2HelloIsTheSnapshotWithTheWebSocketALPN (SURV-6a'): the outer hello of ws2 is the newest
// Chrome TCP snapshot field by field, JA4 included, with one change that is the carrier's own: the
// ALPN and ALPS of a WebSocket socket are http/1.1 only. Nothing is read from the accepted
// divergences list. The JA4 may differ from the snapshot in its two ALPN characters and nowhere
// else.
func TestWS2HelloIsTheSnapshotWithTheWebSocketALPN(t *testing.T) {
	ref := newestTCPReference(t)
	files, _ := os.ReadDir("../reality2/chromefp/testdata")
	var want chromefp.Sample
	for _, f := range files {
		if f.Name() == "chrome-"+ref.Chrome+"-tcp.json" {
			b, err := os.ReadFile("../reality2/chromefp/testdata/" + f.Name())
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(b, &want); err != nil {
				t.Fatal(err)
			}
		}
	}
	if want.JA4 == "" {
		t.Fatalf("snapshot of Chrome %s not read", ref.Chrome)
	}
	for i := 0; i < 10; i++ {
		d := NewDialer(DialerConfig{})
		spec, err := outerHelloSpec(d.cfg)
		if err != nil {
			t.Fatal(err)
		}
		got := ws2HelloOf(t, spec)
		for _, line := range chromefp.Compare(&want, got) {
			switch {
			case strings.HasPrefix(line, "alpn: chrome h2 http/1.1, ours [http/1.1]"), strings.HasPrefix(line, "alpn:"):
				// the carrier's own change
			case strings.HasPrefix(line, "alps:"):
			case strings.HasPrefix(line, "ja4:"):
				w, g := ja4Parts(t, want.JA4), ja4Parts(t, got.JA4)
				if w[1] != g[1] || w[2] != g[2] || strings.TrimSuffix(w[0], "h2") != strings.TrimSuffix(g[0], "h1") {
					t.Errorf("ws2 JA4 %s differs from the snapshot %s by more than the ALPN", got.JA4, want.JA4)
				}
			default:
				t.Errorf("ws2 hello differs from Chrome %s: %s", ref.Chrome, line)
			}
		}
		if !slices.Equal(got.ALPN, []string{"http/1.1"}) || !slices.Equal(got.ALPS, []string{"http/1.1"}) {
			t.Fatalf("ws2 ALPN %v, ALPS %v; both must be http/1.1", got.ALPN, got.ALPS)
		}
	}
}

func ja4Parts(t *testing.T, ja4 string) []string {
	t.Helper()
	p := strings.Split(ja4, "_")
	if len(p) != 3 {
		t.Fatalf("not a JA4: %q", ja4)
	}
	return p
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
