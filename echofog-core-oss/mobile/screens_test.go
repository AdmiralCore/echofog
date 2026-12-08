package mobile

import (
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// page calls a method of the allow list the way the web view does, with a JSON array.
func page[T any](t *testing.T, method string, args ...any) (T, error) {
	t.Helper()
	if args == nil {
		args = []any{}
	}
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	var out T
	res, err := Call(method, string(raw))
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal([]byte(res), &out); err != nil {
		t.Fatalf("%s answered %q: %v", method, res, err)
	}
	return out, nil
}

func must[T any](t *testing.T, method string, args ...any) T {
	t.Helper()
	out, err := page[T](t, method, args...)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return out
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(25 * time.Second); !ok(); time.Sleep(150 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never: " + what)
		}
	}
}

type entryView struct {
	Link      string `json:"link"`
	PeerID    string `json:"peerId"`
	Addr      string `json:"addr"`
	Kind      string `json:"kind"`
	Connected bool   `json:"connected"`
	Enabled   bool   `json:"enabled"`
}

type bootstrapView struct {
	BuiltIn  []entryView `json:"builtIn"`
	Custom   []entryView `json:"custom"`
	Peers    int         `json:"peers"`
	Protocol int         `json:"protocol"`
}

// The country and the entry node, as the page calls them, with the names and shapes of the desktop's cards.
func TestTheScreensOfAFirstRun(t *testing.T) {
	host, line := entryHost(t)
	startApp(t, t.TempDir(), newAppCallbacks(), &xorStore{}, "")
	defer func() { _ = Stop() }()

	if _, err := page[any](t, "SetCountry", "Germany"); err == nil || !strings.Contains(err.Error(), "Страна") {
		t.Fatalf("a country that is no code: %v", err)
	}
	must[any](t, "SetCountry", "de")
	country := must[map[string]any](t, "GetCountry")
	if country["protocol"] != float64(2) || country["code"] != "DE" || country["source"] != "set" || country["detected"] != "DE" {
		t.Fatalf("GetCountry = %v", country)
	}

	empty := must[bootstrapView](t, "GetBootstrapNodes")
	if empty.Protocol != 2 || empty.BuiltIn == nil || empty.Custom == nil || len(empty.Custom) != 0 {
		t.Fatalf("GetBootstrapNodes with no entry = %+v", empty)
	}
	// a bare address names no node, so it could not be kept and dialed again
	bare := line[:strings.Index(line, "&device=")]
	for _, bad := range []string{"nonsense", bare, line + "\n" + bare} {
		if _, err := page[any](t, "AddBootstrapNode", bad); err == nil || strings.Contains(err.Error(), "127.0.0.1") {
			t.Fatalf("a line that names no one node: %v", err)
		}
	}
	must[any](t, "AddBootstrapNode", line)
	hostDevice := host.device.ID()
	eventually(t, "the entry node is connected", func() bool {
		st := must[bootstrapView](t, "GetBootstrapNodes")
		return len(st.Custom) == 1 && st.Custom[0].Connected && st.Peers > 0
	})
	st := must[bootstrapView](t, "GetBootstrapNodes")
	if e := st.Custom[0]; e.Link != line || e.Kind != "device" || !e.Enabled ||
		e.PeerID != hex.EncodeToString(hostDevice[:]) || !strings.HasPrefix(e.Addr, "127.0.0.1:") {
		t.Fatalf("the kept entry = %+v", e)
	}
	if !must[bool](t, "CheckBootstrapNode", line) {
		t.Fatal("the entry node does not answer its check")
	}
	must[any](t, "RemoveBootstrapNode", line)
	if st := must[bootstrapView](t, "GetBootstrapNodes"); len(st.Custom) != 0 {
		t.Fatalf("after the removal: %+v", st.Custom)
	}
	must[any](t, "AddBootstrapNode", line)
}
