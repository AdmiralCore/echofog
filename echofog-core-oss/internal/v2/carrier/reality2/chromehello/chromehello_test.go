package chromehello_test

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	utls "github.com/refraction-networking/utls"

	"github.com/echofog/echofog-core/internal/v2/carrier/reality2/chromefp"
	"github.com/echofog/echofog-core/internal/v2/carrier/reality2/chromehello"
)

const testdata = "../chromefp/testdata"

func newestTCP(t *testing.T) (*chromefp.Sample, string) { return newest(t, "tcp") }

// newest is the newest stored Chrome snapshot of a transport ("tcp" or "ws"): the reference of the product.
func newest(t *testing.T, transport string) (*chromefp.Sample, string) {
	t.Helper()
	tcpFile := regexp.MustCompile(`^chrome-(\d+(?:\.\d+)*)-` + transport + `\.json$`)
	ents, err := os.ReadDir(testdata)
	if err != nil {
		t.Fatal(err)
	}
	var best string
	var bestV []int
	for _, e := range ents {
		m := tcpFile.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		var v []int
		for _, p := range strings.Split(m[1], ".") {
			n, _ := strconv.Atoi(p)
			v = append(v, n)
		}
		if best == "" || slices.Compare(bestV, v) < 0 {
			best, bestV = m[1], v
		}
	}
	if best == "" {
		t.Fatal("no Chrome " + transport + " snapshot in testdata")
	}
	b, err := os.ReadFile(filepath.Join(testdata, "chrome-"+best+"-"+transport+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var s chromefp.Sample
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return &s, best
}

// helloOf sends the hello of spec over a pipe and returns the parsed handshake message and its
// extension order as sent.
func helloOf(t *testing.T, spec utls.ClientHelloSpec) (*chromefp.Sample, []uint16) {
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
	return s, extensionOrder(body)
}

// extensionOrder lists the extension types of a ClientHello in the order they are on the wire.
func extensionOrder(h []byte) []uint16 {
	p := 4 + 2 + 32
	p += 1 + int(h[p])
	p += 2 + int(binary.BigEndian.Uint16(h[p:]))
	p += 1 + int(h[p])
	end := p + 2 + int(binary.BigEndian.Uint16(h[p:]))
	p += 2
	var out []uint16
	for p+4 <= end {
		out = append(out, binary.BigEndian.Uint16(h[p:]))
		p += 4 + int(binary.BigEndian.Uint16(h[p+2:]))
	}
	return out
}

// The product test of SURV-6a': the hello is the newest snapshot, field by field, JA4 included.
// No allow-list is consulted. Chrome permutes the extensions and draws the GREASE values per
// connection, so it is checked many times.
func TestTCPHelloEqualsNewestSnapshot(t *testing.T) {
	want, version := newestTCP(t)
	if chromehello.Major != strings.SplitN(version, ".", 2)[0] {
		t.Errorf("chromehello writes out Chrome %s, the newest snapshot is %s: write the new hello", chromehello.Major, version)
	}
	orders := map[string]bool{}
	for i := 0; i < 25; i++ {
		got, order := helloOf(t, chromehello.TCPSpec())
		for _, d := range chromefp.Compare(want, got) {
			t.Fatalf("connection %d differs from Chrome %s: %s", i, version, d)
		}
		orders[strings.Join(strings2(order), ",")] = true
	}
	if len(orders) < 2 {
		t.Errorf("the extension order never changed in 25 connections; Chrome permutes it per connection")
	}
}

func strings2(v []uint16) []string {
	var out []string
	for _, x := range v {
		out = append(out, strconv.Itoa(int(x)))
	}
	return out
}

// The comparison is able to fail: the uTLS Chrome 133 preset is not the snapshot, and the lines say
// where.
func TestThePresetIsNotTheSnapshot(t *testing.T) {
	want, _ := newestTCP(t)
	spec, err := utls.UTLSIdToSpec(utls.HelloChrome_Auto)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := helloOf(t, spec)
	d := chromefp.Compare(want, got)
	if len(d) == 0 {
		t.Fatal("the uTLS preset compares equal to the newest Chrome snapshot; the test cannot tell them apart")
	}
	if !strings.Contains(strings.Join(d, "\n"), "ja4") {
		t.Fatalf("no ja4 difference reported: %v", d)
	}
}

// The signature algorithms start with a GREASE value; Chrome draws it per connection, so a fixed
// 0x0a0a would be a constant a passive observer can count.
func TestSigAlgGreaseIsDrawnPerConnection(t *testing.T) {
	seen := map[uint16]bool{}
	for i := 0; i < 40; i++ {
		for _, e := range chromehello.TCPSpec().Extensions {
			if s, ok := e.(*utls.SignatureAlgorithmsExtension); ok {
				first := uint16(s.SupportedSignatureAlgorithms[0])
				if first&0x0f0f != 0x0a0a || first>>8 != first&0xff {
					t.Fatalf("the first signature algorithm %#04x is not a GREASE value", first)
				}
				seen[first] = true
			}
		}
	}
	if len(seen) < 2 {
		t.Fatalf("the signature-algorithm GREASE never changed in 40 builds: %v", seen)
	}
}

// rawTrustAnchors reads the trust_anchors body (0xca34) out of a stored raw capture of Chrome.
func rawTrustAnchors(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(testdata, name))
	if err != nil {
		t.Fatal(err)
	}
	h, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	p := 4 + 2 + 32
	p += 1 + int(h[p])
	p += 2 + int(binary.BigEndian.Uint16(h[p:]))
	p += 1 + int(h[p])
	end := p + 2 + int(binary.BigEndian.Uint16(h[p:]))
	p += 2
	for p+4 <= end {
		n := int(binary.BigEndian.Uint16(h[p+2:]))
		if binary.BigEndian.Uint16(h[p:]) == 0xca34 {
			return h[p+4 : p+4+n]
		}
		p += 4 + n
	}
	t.Fatalf("%s has no trust_anchors extension", name)
	return nil
}

// The trust_anchors body is Chrome's own, byte for byte: the list is the same on every connection
// of one version, TCP and WebSocket alike, and a parser of the extension tells a made-up one at once
// (SURV-6a' return, D-2). The captures are the raw hellos in testdata.
func TestTrustAnchorsBodyIsChromes(t *testing.T) {
	_, version := newestTCP(t)
	want := rawTrustAnchors(t, "chrome-"+version+"-tcp.hello.hex")
	if ws := rawTrustAnchors(t, "chrome-"+version+"-ws.hello.hex"); !slices.Equal(want, ws) {
		t.Fatal("the stored TCP and WebSocket captures carry different trust_anchors bodies")
	}
	if len(want) != 186 {
		t.Fatalf("the capture's trust_anchors body is %d bytes", len(want))
	}
	for i := 0; i < 5; i++ {
		for name, spec := range map[string]utls.ClientHelloSpec{"tcp": chromehello.TCPSpec(), "ws": chromehello.WSSpec()} {
			var body []byte
			for _, e := range spec.Extensions {
				if g, ok := e.(*utls.GenericExtension); ok && g.Id == 0xca34 {
					body = g.Data
				}
			}
			if !slices.Equal(body, want) {
				t.Fatalf("%s: trust_anchors body %x, Chrome sends %x", name, body, want)
			}
		}
	}
}

// The WebSocket socket of Chrome 157 has no ALPS at all: ALPN is http/1.1 and 0x44cd is absent
// (SURV-6a' return, D-1). The hello equals the newest ws snapshot, JA4 included.
func TestWSHelloEqualsNewestWSSnapshot(t *testing.T) {
	want, version := newest(t, "ws")
	for i := 0; i < 25; i++ {
		got, order := helloOf(t, chromehello.WSSpec())
		got.Transport = "ws"
		for _, d := range chromefp.Compare(want, got) {
			t.Fatalf("connection %d differs from Chrome %s (WebSocket): %s", i, version, d)
		}
		if slices.Contains(order, 0x44cd) || slices.Contains(order, 0x4469) {
			t.Fatalf("the WebSocket hello carries ALPS: %v", order)
		}
	}
}

func TestSpecForIsOnlyTheEchoFogID(t *testing.T) {
	if _, ok := chromehello.SpecFor(chromehello.ID); !ok {
		t.Fatal("SpecFor does not know chromehello.ID")
	}
	if _, ok := chromehello.SpecFor(utls.HelloChrome_Auto); ok {
		t.Fatal("SpecFor answers for a uTLS preset")
	}
	if chromehello.ID.Version != chromehello.Major {
		t.Fatalf("ID version %q, Major %q", chromehello.ID.Version, chromehello.Major)
	}
}
