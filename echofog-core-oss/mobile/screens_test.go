package mobile

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/mobile/internal/bridge"
)

// firstScreens is the whole allow list: what the screens of a first run call. A new name is a
// reviewed change (docs/design/android-client.md §2.2), so it is written here too.
var firstScreens = []string{
	"AddBootstrapNode", "CheckBootstrapNode", "GetBootstrapNodes", "GetCountry",
	"PhoneAddContact", "PhoneContactLink", "PhoneContacts", "PhoneHistory", "PhoneSelf", "PhoneSend",
	"RemoveBootstrapNode", "SetCountry",
}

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

type phoneContactView struct {
	Node  string `json:"node"`
	Alias string `json:"alias"`
}

type phoneMessageView struct {
	ID   string `json:"id"`
	Mine bool   `json:"mine"`
	Text string `json:"text"`
	TS   int64  `json:"ts"`
}

// The screens of a first run, as the page calls them: the country and the entry node with the names
// and shapes of the desktop's cards, then a contact and messages for a short screen of the phone's
// own, which the desktop's chat screens replace later (E19-2).
func TestTheScreensOfAFirstRun(t *testing.T) {
	host, line := entryHost(t)
	startApp(t, t.TempDir(), newAppCallbacks(), &xorStore{}, "")
	defer func() { _ = Stop() }()

	if got := cur.methods.Names(); !slices.Equal(got, firstScreens) {
		t.Fatalf("the allow list = %v, want %v", got, firstScreens)
	}
	for _, name := range []string{"Register", "Recover", "CreateAccount", "CheckPhrase", "NewMnemonic", "ChatSend", "self", "entry_join"} {
		if _, err := Call(name, `[]`); !errors.Is(err, bridge.ErrNotAllowed) {
			t.Errorf("Call(%s, []) = %v, want ErrNotAllowed", name, err)
		}
	}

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

	self := call(t, "self", "{}")["node"].(string)
	if got := must[string](t, "PhoneSelf"); got != self {
		t.Fatalf("PhoneSelf = %q", got)
	}
	var own string
	eventually(t, "the phone has a contact link", func() bool {
		l, err := page[string](t, "PhoneContactLink")
		own = l
		return err == nil && strings.HasPrefix(l, "echofog://")
	})
	if got := must[[]phoneContactView](t, "PhoneContacts"); got == nil || len(got) != 0 {
		t.Fatalf("contacts of a new account = %v", got)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	theirs, err := host.app.ContactLink(ctx)
	if err != nil {
		t.Fatalf("the host's link: %v", err)
	}
	if _, err := page[any](t, "PhoneAddContact", "echofog://join?v=2&card=broken"); err == nil || strings.Contains(err.Error(), "broken") {
		t.Fatalf("a broken link: %v", err)
	}
	added := must[phoneContactView](t, "PhoneAddContact", " "+theirs.URL+"\n")
	hostNode := host.account.NodeID()
	if added.Node != hex.EncodeToString(hostNode[:]) {
		t.Fatalf("added %q", added.Node)
	}
	if got := must[[]phoneContactView](t, "PhoneContacts"); len(got) != 1 || got[0].Node != added.Node {
		t.Fatalf("contacts = %v", got)
	}
	if got := must[[]phoneMessageView](t, "PhoneHistory", added.Node); got == nil || len(got) != 0 {
		t.Fatalf("the history of a new contact = %v", got)
	}
	if _, err := page[any](t, "PhoneSend", added.Node, "  "); err == nil {
		t.Fatal("an empty message was sent")
	}
	must[any](t, "PhoneSend", added.Node, "from the phone")

	if _, err := host.app.AddByLink(ctx, own); err != nil {
		t.Fatalf("the host adds the phone: %v", err)
	}
	ref := app.ChatRef{Kind: "dm", ID: self}
	eventually(t, "the phone's message reaches the other side", func() bool {
		p, err := host.app.ChatHistory(ctx, ref, "", 20)
		if err != nil {
			return false
		}
		return slices.ContainsFunc(p.Messages, func(m convlog.Message) bool { return m.Text == "from the phone" && !m.Mine })
	})
	if _, err := host.app.ChatSend(ctx, ref, app.SendReq{Text: "to the phone"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the answer is in the phone's history", func() bool {
		h := must[[]phoneMessageView](t, "PhoneHistory", added.Node)
		// oldest first, as a screen shows them
		return len(h) == 2 && h[0].Text == "from the phone" && h[0].Mine && h[1].Text == "to the phone" && !h[1].Mine &&
			h[0].ID != "" && h[0].TS > 0 && h[0].TS <= h[1].TS
	})
}
