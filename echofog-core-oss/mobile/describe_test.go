package mobile

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/mobile/internal/bridge"
)

type described struct {
	Kind     string `json:"kind"`
	Address  string `json:"address"`
	Node     string `json:"node"`
	Replaces bool   `json:"replaces"`
}

func describe(t *testing.T, method, value string) (described, error) {
	t.Helper()
	var d described
	out, err := DescribeCall(method, value)
	if err != nil {
		return d, err
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("DescribeCall answered %q: %v", out, err)
	}
	return d, nil
}

// The host's question before a call of the page names what the core itself reads in the line or the
// link: the address, whose it is and whether it replaces the entry node. The page chooses the string,
// so two strings must not make the same question, and no second parser may read it differently.
func TestTheHostCanSayWhatItAsksAbout(t *testing.T) {
	if _, err := DescribeCall("AddBootstrapNode", "x"); !errors.Is(err, errNotStarted) {
		t.Fatalf("before Start: %v", err)
	}
	host, line := entryHost(t)
	startApp(t, t.TempDir(), &fakeCallbacks{}, &xorStore{}, "")
	defer func() { _ = Stop() }()
	// it is the host's, never the page's
	if _, err := Call("DescribeCall", `["AddBootstrapNode","x"]`); !errors.Is(err, bridge.ErrNotAllowed) {
		t.Fatalf("the page reached it: %v", err)
	}

	dev := host.device.ID()
	d, err := describe(t, "AddBootstrapNode", " "+line+"\n")
	if err != nil {
		t.Fatal(err)
	}
	address := strings.SplitN(strings.TrimPrefix(line, "reality2-quic://"), "?", 2)[0]
	if d.Kind != "address" || d.Address != address || d.Node != hex.EncodeToString(dev[:4]) || d.Replaces {
		t.Fatalf("an address line = %+v, want %s of %x", d, address, dev[:4])
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	link, err := host.app.ContactLink(ctx)
	if err != nil {
		t.Fatal(err)
	}
	d, err = describe(t, "AddBootstrapNode", link.URL)
	if err != nil {
		t.Fatal(err)
	}
	if d.Kind != "link" || d.Node != hex.EncodeToString(dev[:4]) || !strings.HasPrefix(d.Address, "127.0.0.1:") {
		t.Fatalf("a link as an entry = %+v", d)
	}

	if n := len(cur.rt.Status().Sessions); n != 0 {
		t.Fatalf("describing a line dialed: %d sessions", n)
	}
	must[any](t, "AddBootstrapNode", line)
	if d, _ := describe(t, "AddBootstrapNode", line); d.Replaces {
		t.Fatal("the same line replaces nothing")
	}
	if d, _ := describe(t, "AddBootstrapNode", link.URL); d.Replaces {
		t.Fatal("the entry nodes are a list: another line forgets none, and the question must not say it does")
	}

	node := host.account.NodeID()
	d, err = describe(t, "PhoneAddContact", link.URL)
	if err != nil {
		t.Fatal(err)
	}
	if d.Kind != "contact" || d.Node != hex.EncodeToString(node[:4]) {
		t.Fatalf("a contact link = %+v", d)
	}

	for _, bad := range [][2]string{
		{"AddBootstrapNode", "nonsense"}, {"PhoneAddContact", "echofog://join?v=2&card=broken"},
		{"SetCountry", "de"}, {"PhoneSend", link.URL},
	} {
		if out, err := DescribeCall(bad[0], bad[1]); err == nil || strings.Contains(err.Error(), "broken") {
			t.Errorf("DescribeCall(%s) = %q, %v", bad[0], out, err)
		}
	}
}
