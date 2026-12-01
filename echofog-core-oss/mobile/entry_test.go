package mobile

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier/reality2"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// entryHost starts a node with one reality2-quic listener on loopback and returns the entry line that
// names it, as `echofog-node v2 entry` prints one.
func entryHost(t *testing.T) (*instance, string) {
	t.Helper()
	cover := newCover(t)
	cert := testCert(t)
	var line string
	host, err := open(config{DataDir: t.TempDir(), Platform: "server", Ephemeral: true}, nil, func(dev *identity.Device) ([]cards.Listener, []node.ListenerSource, error) {
		maskPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			return nil, nil, err
		}
		udp, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			return nil, nil, err
		}
		port := udp.LocalAddr().(*net.UDPAddr).Port
		ln, err := reality2.Listen(udp, reality2.ListenerConfig{
			Cover:     reality2.CoverProfile{Group: tls.X25519, Cert: &cert},
			Masks:     []reality2.MaskKey{{Private: maskPriv}},
			Addrs:     []string{reality2.AddressString("127.0.0.1", uint32(port))},
			CoverAddr: cover,
		})
		if err != nil {
			return nil, nil, err
		}
		id := dev.ID()
		line = fmt.Sprintf("reality2-quic://127.0.0.1:%d?mask=%s&sni=cover.example&device=%s",
			port, hex.EncodeToString(maskPriv.PublicKey().Bytes()), hex.EncodeToString(id[:]))
		return []cards.Listener{{
			Suite: objects.SuiteReality2QUIC, Host: "127.0.0.1", Port: uint32(port),
			SNI: "cover.example", Mask: keys.New(keys.X25519, maskPriv.PublicKey().Bytes()),
		}}, []node.ListenerSource{reality2Source{ln}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(host.close)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	t.Cleanup(cancel)
	if err := host.start(ctx); err != nil {
		t.Fatal(err)
	}
	return host, line
}

// A phone gets into the network as the desktop does: the user names the country and the line of an
// entry node. The country stays after a restart; without it a new process dials no QUIC at all.
func TestAnEntryLineJoinsAndTheCountryIsKept(t *testing.T) {
	_, line := entryHost(t)
	dir, ss := t.TempDir(), &xorStore{}
	startApp(t, dir, &fakeCallbacks{}, ss, "")
	defer func() { _ = Stop() }()

	if _, err := Call("set_country", `{"country":"Germany"}`); err == nil {
		t.Fatal("a country that is no two-letter code is taken")
	}
	got := call(t, "set_country", `{"country":"de"}`)
	if got["country"] != "DE" || got["source"] != string(node.CountrySet) {
		t.Fatalf("set_country = %v", got)
	}

	// A line that cannot be read is refused without being repeated: it holds the node's keys.
	bad := "reality2-quic://127.0.0.1:1?mask=abc&sni=cover.example"
	if _, err := Call("entry_join", `{"entry":`+quote(bad)+`}`); err == nil || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("a bad line: %v", err)
	}
	if joined := call(t, "entry_join", `{"entry":`+quote(line)+`}`)["joined"]; joined != true {
		t.Fatalf("joined = %v", joined)
	}
	if st := call(t, "status", "{}"); st["Sessions"] != float64(1) {
		t.Fatalf("status after the join = %v", st)
	}

	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	startApp(t, dir, &fakeCallbacks{}, ss, "")
	if cc, src := cur.rt.OwnCountry(); cc != "DE" || src != node.CountrySet {
		t.Fatalf("the country after a restart = %q from %q", cc, src)
	}
	// "" is automatic again, and it stays so
	call(t, "set_country", `{"country":""}`)
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	startApp(t, dir, &fakeCallbacks{}, ss, "")
	if cc, src := cur.rt.OwnCountry(); src == node.CountrySet {
		t.Fatalf("a cleared country came back: %q", cc)
	}
}

// A phone listens for nobody, so its contact link leads through the entry node it joined by
// (drafts/reach-card.md): without it nobody can add the phone.
func TestAPhoneBehindAnEntryNodeHasAContactLink(t *testing.T) {
	_, line := entryHost(t)
	startApp(t, t.TempDir(), &fakeCallbacks{}, &xorStore{}, "")
	defer func() { _ = Stop() }()
	call(t, "set_country", `{"country":"de"}`)
	if joined := call(t, "entry_join", `{"entry":`+quote(line)+`}`)["joined"]; joined != true {
		t.Fatalf("joined = %v", joined)
	}
	var st map[string]any
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		st = call(t, "access", "{}")
		if link, _ := st["Link"].(string); strings.HasPrefix(link, "echofog://") {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("no contact link: %v", st["LinkError"])
		}
	}
}
