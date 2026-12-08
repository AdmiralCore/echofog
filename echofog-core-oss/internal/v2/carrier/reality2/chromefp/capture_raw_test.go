package chromefp

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"slices"
	"sync"
	"testing"
	"time"
)

// captureChromeWS returns the ClientHello of the socket Chrome opens for `new WebSocket("wss://…")`
// to sampleHost: a page loaded from a data: URL opens it, the loopback server only reads the hello.
// The hello of the WebSocket socket is the one whose ALPN is http/1.1 alone.
func captureChromeWS(t *testing.T, path string) []byte {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var mu sync.Mutex
	var hello []byte
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
				if h := readTLSClientHello(c); h != nil && hasSNI(h) {
					if s, err := Parse(h); err == nil && slices.Equal(s.ALPN, []string{"http/1.1"}) {
						mu.Lock()
						if hello == nil {
							hello = h
						}
						mu.Unlock()
					}
				}
			}()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	page := fmt.Sprintf("data:text/html,<script>new WebSocket('wss://%s:%d/ws')</script>", sampleHost, port)
	runChrome(t, path, port, false, func() bool { mu.Lock(); defer mu.Unlock(); return hello != nil }, 25*time.Second, page)
	mu.Lock()
	defer mu.Unlock()
	if hello == nil {
		t.Fatal("Chrome opened no WebSocket socket to the loopback server")
	}
	return hello
}

// TestCaptureRaw writes what the product tests compare with: the shape of Chrome's WebSocket hello
// (chrome-<version>-ws.json) and the raw ClientHello of the TCP and WebSocket connections
// (chrome-<version>-{tcp,ws}.hello.hex). Only with CHROMEFP_UPDATE=1 and an installed stable
// Chrome; nothing leaves the machine. A hello holds no secret: the client random, the session id and
// the key-share values are drawn per connection and mean nothing without the private keys, which
// Chrome keeps.
func TestCaptureRaw(t *testing.T) {
	if os.Getenv("CHROMEFP_UPDATE") != "1" {
		t.Skip("CHROMEFP_UPDATE=1 writes the raw captures into testdata")
	}
	path, ver := findChrome()
	if path == "" {
		t.Skip("no stable Chrome on this machine")
	}
	for _, tc := range []struct {
		name    string
		capture func(*testing.T, string) []byte
		shape   bool
	}{{"tcp", captureChromeTCP, false}, {"ws", captureChromeWS, true}} {
		h := tc.capture(t, path)
		if err := os.WriteFile(fmt.Sprintf("testdata/chrome-%s-%s.hello.hex", ver, tc.name), []byte(hex.EncodeToString(h)+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if !tc.shape {
			continue
		}
		s, err := Parse(h)
		if err != nil {
			t.Fatal(err)
		}
		s.Source, s.Chrome, s.Transport = "chrome", ver, "ws"
		b, _ := json.MarshalIndent(s, "", " ")
		if err := os.WriteFile(fmt.Sprintf("testdata/chrome-%s-%s.json", ver, tc.name), append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
