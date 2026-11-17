package ws2

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	utls "github.com/refraction-networking/utls"
)

// This is the ws2 half of the SURV-1 check. The stored Chrome samples and the list of accepted
// divergences live in reality2/chromefp/testdata; this test compares the two things ws2 decides on
// its own — the User-Agent it sends and the ALPN/ALPS of the outer hello it builds — with that
// reference, and keeps the list honest for the ws2 entries. The hello shape itself (JA4, extension
// set, signature algorithms, body lengths) is covered by TestProfileMatchesStoredChromeSample.
const ws2KnownFile = "../reality2/chromefp/testdata/known-divergences.json"

// The task that owns the ws2 divergences (SURV-3: User-Agent from the profile version, ALPS/ALPN
// consistent with the reference). "permanent" marks a divergence that is inherent to the carrier
// and cannot be closed without changing the WebSocket transport; its reason says why.
const (
	ws2FixTask       = "SURV-3"
	ws2PermanentTask = "permanent"
)

type ws2KnownEntry struct {
	Divergence string `json:"divergence"`
	Reason     string `json:"reason"`
	Task       string `json:"task"`
}

type ws2Known struct {
	Chrome string          `json:"chrome"`
	WS2    []ws2KnownEntry `json:"ws2"`
}

// chromeTCPReference is the newest stored Chrome TCP sample: the browser hello the ws2 outer
// connection imitates, including its ALPN.
type chromeTCPReference struct {
	Chrome string   `json:"chrome"`
	ALPN   []string `json:"alpn"`
}

func loadWS2Known(t *testing.T) ws2Known {
	t.Helper()
	b, err := os.ReadFile(ws2KnownFile)
	if err != nil {
		t.Fatalf("%s: %v", ws2KnownFile, err)
	}
	var k ws2Known
	if err := json.Unmarshal(b, &k); err != nil {
		t.Fatalf("%s: %v", ws2KnownFile, err)
	}
	return k
}

func versionParts(v string) []int {
	var out []int
	for _, p := range strings.Split(v, ".") {
		n, _ := strconv.Atoi(p)
		out = append(out, n)
	}
	return out
}

func versionLess(a, b []int) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return len(a) < len(b)
}

// newestWSReference reads the newest chrome-<version>-ws.json: the hello of the socket Chrome opens
// for a WebSocket, the one the ws2 outer connection imitates, ALPN included.
func newestWSReference(t *testing.T) chromeTCPReference {
	t.Helper()
	files, err := filepath.Glob("../reality2/chromefp/testdata/chrome-*-ws.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no stored Chrome WebSocket sample next to the ws2 package: %v", err)
	}
	var best chromeTCPReference
	bestVersion := ""
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var r chromeTCPReference
		if err := json.Unmarshal(b, &r); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if bestVersion == "" || versionLess(versionParts(bestVersion), versionParts(r.Chrome)) {
			best, bestVersion = r, r.Chrome
		}
	}
	return best
}

// outerHello is the hello dialTLS sends, built by the same function the dialer uses. It returns
// the final ALPN and the ALPS protocols the same spec advertises.
func outerHello(t *testing.T) (ua, helloVersion string, alpn, alps []string) {
	t.Helper()
	d := NewDialer(DialerConfig{})
	spec, err := outerHelloSpec(d.cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, ext := range spec.Extensions {
		if a, ok := ext.(*utls.ALPNExtension); ok {
			alpn = slices.Clone(a.AlpnProtocols)
		}
	}
	for _, ext := range spec.Extensions {
		switch a := ext.(type) {
		case *utls.ApplicationSettingsExtension:
			alps = append(alps, a.SupportedProtocols...)
		case *utls.ApplicationSettingsExtensionNew:
			alps = append(alps, a.SupportedProtocols...)
		}
	}
	return d.cfg.UserAgent, d.cfg.Hello.Version, alpn, alps
}

var chromeMajorRE = regexp.MustCompile(`Chrome/(\d+)\.`)

// TestWS2UserAgentFollowsProfile pins SURV-3: the User-Agent is derived from the hello profile the
// dialer actually sends, not from a literal. A Chrome/131 UA over a Chrome 133 hello is a
// contradiction a passive observer reads directly.
func TestWS2UserAgentFollowsProfile(t *testing.T) {
	ua, helloVersion, _, _ := outerHello(t)
	m := chromeMajorRE.FindStringSubmatch(ua)
	if m == nil {
		t.Fatalf("the User-Agent has no Chrome major: %q", ua)
	}
	if m[1] != helloVersion {
		t.Fatalf("User-Agent major %s, hello profile %s", m[1], helloVersion)
	}
}

// TestWS2ALPSAgreesWithALPN pins SURV-3: the application-settings extension of one hello must not
// advertise a protocol its ALPN does not offer. A hello whose ALPN says http/1.1 and whose ALPS
// says h2 contradicts itself; no browser sends that.
func TestWS2ALPSAgreesWithALPN(t *testing.T) {
	_, _, alpn, alps := outerHello(t)
	if len(alpn) == 0 {
		t.Fatal("the outer hello offers no ALPN")
	}
	for _, p := range alps {
		if !slices.Contains(alpn, p) {
			t.Fatalf("ALPS offers %q, ALPN %v", p, alpn)
		}
	}
}

// TestWS2HelloMatchesReference fails on a ws2 divergence that is not in known-divergences.json,
// and on a ws2 entry without a reason or the SURV-3 link.
func TestWS2HelloMatchesReference(t *testing.T) {
	k := loadWS2Known(t)
	reference := newestWSReference(t)
	if k.Chrome != reference.Chrome {
		t.Errorf("%s is for Chrome %s, the stored TCP reference is %s", ws2KnownFile, k.Chrome, reference.Chrome)
	}

	ua, helloVersion, alpn, alps := outerHello(t)
	var got []string
	if m := chromeMajorRE.FindStringSubmatch(ua); m == nil {
		t.Errorf("the default User-Agent has no Chrome major: %q", ua)
	} else if m[1] != helloVersion {
		got = append(got, fmt.Sprintf("user_agent_chrome_major: profile %s, ours %s", helloVersion, m[1]))
	}
	if !slices.Equal(alpn, reference.ALPN) {
		got = append(got, fmt.Sprintf("alpn: chrome %s, ours %s", strings.Join(reference.ALPN, ","), strings.Join(alpn, ",")))
	}
	// The narrowed list must stay a subset of what Chrome offers: http/1.1 is in the reference,
	// so the hello is a valid Chrome hello with fewer protocols, not an unknown one.
	for _, p := range alpn {
		if !slices.Contains(reference.ALPN, p) {
			t.Errorf("ws2 ALPN offers %q, which the reference Chrome %s does not: %v", p, reference.Chrome, reference.ALPN)
		}
	}
	for _, p := range alps {
		if !slices.Contains(alpn, p) {
			got = append(got, fmt.Sprintf("alps_vs_alpn: alpn %s, alps %s", strings.Join(alpn, ","), strings.Join(alps, ",")))
			break
		}
	}

	have := map[string]bool{}
	for _, d := range got {
		have[d] = true
	}
	want := map[string]bool{}
	for _, e := range k.WS2 {
		if strings.TrimSpace(e.Divergence) == "" {
			t.Errorf("%s: ws2 entry without a divergence text", ws2KnownFile)
			continue
		}
		if strings.TrimSpace(e.Reason) == "" {
			t.Errorf("%s: ws2 divergence has no reason: %s", ws2KnownFile, e.Divergence)
		}
		if e.Task != ws2FixTask && e.Task != ws2PermanentTask {
			t.Errorf("%s: ws2 divergence must point at %s (or be permanent with a reason): %s", ws2KnownFile, ws2FixTask, e.Divergence)
		}
		if want[e.Divergence] {
			t.Errorf("%s: ws2 divergence listed twice: %s", ws2KnownFile, e.Divergence)
		}
		want[e.Divergence] = true
		if !have[e.Divergence] {
			t.Errorf("listed ws2 divergence is gone (remove it from %s): %s", ws2KnownFile, e.Divergence)
		}
	}
	for _, d := range got {
		if !want[d] {
			t.Errorf("NEW ws2 divergence from Chrome: %s", d)
		}
	}
}
