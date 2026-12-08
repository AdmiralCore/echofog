package servernode_test

import (
	"context"
	"crypto/ecdh"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/hkdf"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/servernode"
)

// freeCoverPort returns a port free both for TCP and UDP on loopback: the two reality2
// listeners of a profile share one bind.
func freeCoverPort(t *testing.T) int {
	t.Helper()
	for p := 20000; p < 40000; p++ {
		addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(p))
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			continue
		}
		pc, err := net.ListenPacket("udp", addr)
		if err != nil {
			_ = ln.Close()
			continue
		}
		_ = pc.Close()
		_ = ln.Close()
		return p
	}
	t.Fatal("no port free for both TCP and UDP")
	return 0
}

func itoa(n int) string { return strconv.Itoa(n) }

// coverProfile creates a profile whose only carriers are the reality2 pair: one bind that serves
// TCP and UDP with the cover's certificate and the cover's masking key.
func coverProfile(t *testing.T) (string, servernode.Config) {
	t.Helper()
	port := freeCoverPort(t)
	site := t.TempDir()
	if err := os.WriteFile(filepath.Join(site, "index.html"), []byte("cover"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := servernode.DefaultConfig()
	cfg.Roles = []string{"relay"}
	bind := "127.0.0.1:" + itoa(port)
	cfg.Listen = []servernode.ListenSpec{
		{Suite: "reality2-tcp", Bind: bind, Advertise: "127.0.0.1"},
		{Suite: "reality2-quic", Bind: bind, Advertise: "127.0.0.1"},
	}
	cfg.Cover = "example.org:" + itoa(port)
	cfg.SiteDir = site
	cfg.CoverCert = writeCertKey(t, "example.org", t.TempDir())
	dir := filepath.Join(t.TempDir(), "node")
	if _, err := servernode.Init(dir, cfg); err != nil {
		t.Fatalf("Init: %v", err)
	}
	return dir, cfg
}

// TestCLIEntryRealityLinesHandshake: the line `v2 entry` prints for each camouflaged carrier is
// parsed by bootstrap.Parse and opens a session with the real server node started in this process.
// The line must carry the cover masking key (deriveCoverMask), not the noise3 key: a line with the
// wrong key makes the node serve the cover and the client see a protocol violation.
func TestCLIEntryRealityLinesHandshake(t *testing.T) {
	dir, cfg := coverProfile(t)
	startServer(t, dir)

	code, out, errs := runCLI(nil, "entry", "--data", dir)
	if code != 0 {
		t.Fatalf("entry: %d %q", code, errs)
	}
	lines := entryLines(t, out)
	if len(lines) != 2 {
		t.Fatalf("entry printed %d lines, want one per reality2 listener:\n%s", len(lines), out)
	}
	deviceID, maskPriv := profileKeys(t, dir)
	want := make([]byte, 32)
	if _, err := io.ReadFull(hkdf.New(sha256.New, maskPriv, nil, []byte("echofog/v2/cover-mask")), want); err != nil {
		t.Fatal(err)
	}
	coverKey, err := ecdh.X25519().NewPrivateKey(want)
	if err != nil {
		t.Fatal(err)
	}
	want = coverKey.PublicKey().Bytes()
	seen := map[string]bool{}
	for _, line := range lines {
		scheme, rest, ok := strings.Cut(line, "://")
		if !ok || (scheme != "reality2-tcp" && scheme != "reality2-quic") {
			t.Fatalf("not a reality2 line: %q", line)
		}
		seen[scheme] = true
		if !strings.Contains(rest, "?mask="+hex.EncodeToString(want)) {
			t.Fatalf("%s line does not carry the cover mask (want %s):\n%s", scheme, hex.EncodeToString(want), line)
		}
		if !strings.Contains(rest, "&sni=example.org") {
			t.Fatalf("%s line does not carry the cover's SNI:\n%s", scheme, line)
		}
		if !strings.Contains(rest, "&device="+deviceID) {
			t.Fatalf("%s line does not carry the device id:\n%s", scheme, line)
		}
		if strings.Contains(line, "mask="+hex.EncodeToString(maskPriv)) {
			t.Fatalf("%s line carries the noise3 private key", scheme)
		}
	}
	if !seen["reality2-tcp"] || !seen["reality2-quic"] {
		t.Fatalf("the lines do not cover both reality2 carriers: %v", seen)
	}

	entries, err := bootstrap.Parse(out, time.Now())
	if err != nil {
		t.Fatalf("bootstrap.Parse: %v", err)
	}
	if len(entries) != len(lines) {
		t.Fatalf("parsed %d entries from %d lines", len(entries), len(lines))
	}
	client := newClient(t)
	svc := bootstrap.New(client, entries, time.Now)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	for i, e := range entries {
		if e.Kind != bootstrap.KindDevice {
			t.Fatalf("entry %d is kind %d, want a device entry", i, e.Kind)
		}
		if !svc.Check(ctx, e) {
			t.Fatalf("entry %d (suite %d) did not reach the server node", i, e.Addr.GetSuite())
		}
	}
	_ = cfg
}

// A profile with no noise3 listener prints no noise3 line; with one, each listener gets its line.
func TestCLIEntryPrintsNoise3OnlyWhenItHasTheListener(t *testing.T) {
	dir, _ := coverProfile(t)
	code, out, errs := runCLI(nil, "entry", "--data", dir)
	if code != 0 {
		t.Fatalf("entry: %d %q", code, errs)
	}
	if strings.Contains(out, "noise3://") {
		t.Fatalf("entry printed a noise3 line without a noise3 listener:\n%s", out)
	}
}
