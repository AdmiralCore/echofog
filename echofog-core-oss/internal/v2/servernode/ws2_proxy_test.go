package servernode_test

import (
	"context"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/servernode"
)

const cdnHeader = "CF-Connecting-IP"

// behindCDN runs a ws2 server with the proxy setting behind a CDN that puts header (when not empty)
// in the client address header, opens a session through it and gives the address the server took
// for the caller's, with the server's log.
func behindCDN(t *testing.T, proxy *servernode.WS2ProxySpec, header ...string) (netip.AddrPort, string) {
	t.Helper()
	backend := freeTCPPort(t)
	target, _ := url.Parse("http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(backend)))
	forward := httputil.NewSingleHostReverseProxy(target)
	cdn := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del(cdnHeader)
		for _, v := range header {
			r.Header.Add(cdnHeader, v)
		}
		forward.ServeHTTP(w, r)
	}))
	cdn.StartTLS()
	t.Cleanup(cdn.Close)
	roots := x509.NewCertPool()
	roots.AddCert(cdn.Certificate())
	_, cdnPort, _ := net.SplitHostPort(cdn.Listener.Addr().String())

	cfg := servernode.DefaultConfig()
	cfg.Roles = []string{"relay"}
	cfg.Listen = []servernode.ListenSpec{{Suite: "ws2", Bind: net.JoinHostPort("127.0.0.1", strconv.Itoa(backend)), Advertise: "127.0.0.1"}}
	cfg.Cover = "127.0.0.1:" + cdnPort
	cfg.SiteDir = coverSiteDir(t)
	cfg.CoverCert = writeCertKey(t, "127.0.0.1", t.TempDir())
	cfg.WS2Proxy = proxy
	dir := filepath.Join(t.TempDir(), "node")
	if _, err := servernode.Init(dir, cfg); err != nil {
		t.Fatalf("Init: %v", err)
	}
	srv, logs := startServer(t, dir)
	link, err := objects.ParseLink(srv.Status().PublicLink)
	if err != nil {
		t.Fatal(err)
	}
	card, err := objects.VerifyCard(link.Card, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	client := ws2Client(t, roots)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, _, err := client.Session(ctx, node.DeviceID(card.DeviceID), node.DialOpt{Card: card}); err != nil {
		t.Fatalf("a ws2 session through the CDN: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if ss := servernode.Runtime(srv).Status().Sessions; len(ss) > 0 {
			return ss[0].Remote, logs.String()
		}
		if time.Now().After(deadline) {
			t.Fatal("the server has no session")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func trusting(nets ...string) *servernode.WS2ProxySpec {
	return &servernode.WS2ProxySpec{ClientIPHeader: cdnHeader, TrustedProxies: nets}
}

// The client address header counts from a trusted proxy only, and only when it holds one address.
func TestWS2ClientAddressBehindATrustedProxy(t *testing.T) {
	const client = "8.8.8.8"
	for _, tc := range []struct {
		name   string
		proxy  *servernode.WS2ProxySpec
		header []string
		want   string // "" for no address
		warned bool
	}{
		{"a trusted proxy", trusting("127.0.0.0/8"), []string{client}, client, false},
		{"another network", trusting("10.0.0.0/8"), []string{client}, "", false},
		{"no setting", nil, []string{client}, "", false},
		{"a list", trusting("127.0.0.1/32"), []string{client + ", 1.1.1.1"}, "", true},
		{"two headers", trusting("127.0.0.1/32"), []string{client, "1.1.1.1"}, "", true},
		{"no header", trusting("127.0.0.1/32"), nil, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, logs := behindCDN(t, tc.proxy, tc.header...)
			switch {
			case tc.want == "" && got.IsValid():
				t.Fatalf("the server takes %v for the caller's address, want none", got)
			case tc.want != "" && got.Addr().String() != tc.want:
				t.Fatalf("the server takes %v for the caller's address, want %s", got, tc.want)
			}
			if n := strings.Count(logs, "ws2: no client address from the proxy"); (n > 0) != tc.warned || n > 1 {
				t.Fatalf("%d warnings, wanted: %v", n, tc.warned)
			}
			if strings.Contains(logs, client) && tc.warned {
				t.Fatal("the log carries the address")
			}
		})
	}
}

// The setting is whole or absent, and trusts networks, not everybody.
func TestWS2ProxySettingIsChecked(t *testing.T) {
	for name, p := range map[string]*servernode.WS2ProxySpec{
		"no networks":   {ClientIPHeader: cdnHeader},
		"no header":     {TrustedProxies: []string{"10.0.0.0/8"}},
		"a bad header":  {ClientIPHeader: "a b", TrustedProxies: []string{"10.0.0.0/8"}},
		"not a network": trusting("10.0.0.1"),
		"everybody":     trusting("0.0.0.0/0"),
		"everybody v6":  trusting("::/0"),
	} {
		cfg := servernode.DefaultConfig()
		cfg.Listen = []servernode.ListenSpec{{Suite: "noise3", Bind: "127.0.0.1:4430", Advertise: "127.0.0.1"}}
		cfg.WS2Proxy = p
		if _, err := servernode.Init(filepath.Join(t.TempDir(), "node"), cfg); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
