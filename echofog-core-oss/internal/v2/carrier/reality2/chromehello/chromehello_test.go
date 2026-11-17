package chromehello_test

import (
	"encoding/binary"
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

var tcpFile = regexp.MustCompile(`^chrome-(\d+(?:\.\d+)*)-tcp\.json$`)

// newestTCP is the newest stored Chrome TCP snapshot: the reference of the product.
func newestTCP(t *testing.T) (*chromefp.Sample, string) {
	t.Helper()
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
		t.Fatal("no Chrome TCP snapshot in testdata")
	}
	b, err := os.ReadFile(filepath.Join(testdata, "chrome-"+best+"-tcp.json"))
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

// The trust_anchors body is the 186 bytes the snapshot records, shaped as a list of identifiers:
// a 2-byte length, then entries of one length byte and that many bytes. The same bytes go out on
// every connection (Chrome sends the same list from every connection of one version).
func TestTrustAnchorsBody(t *testing.T) {
	var first []byte
	for i := 0; i < 5; i++ {
		var body []byte
		for _, e := range chromehello.TCPSpec().Extensions {
			if g, ok := e.(*utls.GenericExtension); ok && g.Id == 0xca34 {
				body = g.Data
			}
		}
		if len(body) != 186 {
			t.Fatalf("trust_anchors body is %d bytes, the snapshot has 186", len(body))
		}
		if int(binary.BigEndian.Uint16(body)) != len(body)-2 {
			t.Fatalf("trust_anchors list length %d does not fit the body", binary.BigEndian.Uint16(body))
		}
		for p := 2; p < len(body); {
			n := int(body[p])
			if n == 0 || p+1+n > len(body) {
				t.Fatalf("a trust anchor entry at %d is malformed", p)
			}
			p += 1 + n
		}
		if first == nil {
			first = slices.Clone(body)
		} else if !slices.Equal(first, body) {
			t.Fatal("the trust_anchors body changes between builds")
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
