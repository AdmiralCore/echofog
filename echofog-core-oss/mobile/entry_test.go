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

// sessionWith waits until the running node holds a session with the host other than not, and
// returns its id; false says it never did.
func sessionWith(host *instance, not [16]byte, within time.Duration) ([16]byte, bool) {
	want := host.device.ID()
	for end := time.Now().Add(within); ; time.Sleep(100 * time.Millisecond) {
		for _, s := range cur.rt.Status().Sessions {
			if [32]byte(s.Device) == [32]byte(want) && s.SID != not {
				return s.SID, true
			}
		}
		if time.Now().After(end) {
			return [16]byte{}, false
		}
	}
}

// Android ends the process whenever it likes. A new one goes back to the entry node by itself, or no
// message reaches the phone again; one a scheduled job started in suspended dials only for its fetch.
func TestANewProcessGoesBackToItsEntryNode(t *testing.T) {
	settle := fetchSettle
	fetchSettle = 0
	defer func() { fetchSettle = settle }()
	host, line := entryHost(t)
	dir, ss := t.TempDir(), &xorStore{}
	startApp(t, dir, &fakeCallbacks{}, ss, "")
	defer func() { _ = Stop() }()
	call(t, "set_country", `{"country":"de"}`)
	if joined := call(t, "entry_join", `{"entry":`+quote(line)+`}`)["joined"]; joined != true {
		t.Fatalf("joined = %v", joined)
	}

	var none [16]byte
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	startApp(t, dir, &fakeCallbacks{}, ss, "")
	if _, ok := sessionWith(host, none, 20*time.Second); !ok {
		t.Fatal("a new process did not go back to its entry node")
	}

	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	startApp(t, dir, &fakeCallbacks{}, ss, `,"background":"suspended"`)
	if _, ok := sessionWith(host, none, 3*time.Second); ok {
		t.Fatal("a suspended node dialed by itself")
	}
	if err := FetchOnce(20); err != nil {
		t.Fatalf("FetchOnce: %v", err)
	}
	if _, ok := sessionWith(host, none, time.Second); !ok {
		t.Fatal("the fetch of a new process did not reach the entry node")
	}

	// a session that is lost comes back while the app may run
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	startApp(t, dir, &fakeCallbacks{}, ss, "")
	lost, ok := sessionWith(host, none, 20*time.Second)
	if !ok {
		t.Fatal("no session to lose")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, sess, err := cur.rt.Session(ctx, node.DeviceID(host.device.ID()), node.DialOpt{})
	if err != nil {
		t.Fatal(err)
	}
	_ = sess.Close()
	if _, ok := sessionWith(host, lost, 30*time.Second); !ok {
		t.Fatal("a lost session did not come back")
	}
}

// A process a job started in suspended has no session, and its keeper leaves it alone: the fetch
// dials the entry node itself, before it asks the mailbox. The mailbox here dials nothing, so the
// session it finds is the one made before it.
func TestFetchOnceDialsTheEntryNodeBeforeItFetches(t *testing.T) {
	settle := fetchSettle
	fetchSettle = 0
	defer func() { fetchSettle = settle }()
	host, line := entryHost(t)
	dir, ss := t.TempDir(), &xorStore{}
	startApp(t, dir, &fakeCallbacks{}, ss, "")
	defer func() { _ = Stop() }()
	call(t, "set_country", `{"country":"de"}`)
	if joined := call(t, "entry_join", `{"entry":`+quote(line)+`}`)["joined"]; joined != true {
		t.Fatalf("joined = %v", joined)
	}
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	startApp(t, dir, &fakeCallbacks{}, ss, `,"background":"suspended"`)

	var none [16]byte
	// a dial of the start may still be under way: it is over, and left nothing, before the fetch
	if _, ok := sessionWith(host, none, 3*time.Second); ok {
		t.Fatal("a suspended node dialed by itself")
	}
	asked, connected := false, false
	fakeFetch(t, func(context.Context, *node.Runtime) error {
		asked = true
		_, connected = sessionWith(host, none, 0)
		return nil
	})
	if err := FetchOnce(20); err != nil {
		t.Fatalf("FetchOnce: %v", err)
	}
	if !asked || !connected {
		t.Fatalf("the mailbox was asked: %v; with a session with the entry node: %v", asked, connected)
	}
}
