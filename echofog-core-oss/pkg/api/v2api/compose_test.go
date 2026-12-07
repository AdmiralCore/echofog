package v2api

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/clock"
	"github.com/echofog/echofog-core/internal/v2/devlink"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/shape"
	"github.com/echofog/echofog-core/internal/v2/store"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// A host as a desktop and a phone make one: an account, a sealed store, a device, a card builder.
type testHost struct {
	account *identity.Account
	device  *identity.Device
	store   *store.Store
	clock   *clock.Clock
	builder *cards.CardBuilder
	cfg     ComposeConfig
}

func newHost(t *testing.T, listeners []cards.Listener) *testHost {
	t.Helper()
	return newHostWith(t, func(*testHost) []cards.Listener { return listeners })
}

// newHostWith asks for the listeners once the device exists: a listener is masked with its key.
func newHostWith(t *testing.T, listeners func(*testHost) []cards.Listener) *testHost {
	t.Helper()
	phrase, err := identity.NewMnemonic(12)
	if err != nil {
		t.Fatal(err)
	}
	h := &testHost{}
	if h.account, err = identity.FromMnemonic(phrase, ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.account.Destroy)
	prof := node.DefaultProfile(node.PlatformDesktop)
	if h.store, err = store.Open(store.Options{Dir: store.Path(t.TempDir()), Key: h.account.StorageKey(), MemCapMB: prof.MemCapMB}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.store.Close() })
	if h.device, err = DeviceKeys(h.store.Store("v2/test-device"), "keys", false); err != nil {
		t.Fatalf("DeviceKeys: %v", err)
	}
	t.Cleanup(h.device.Destroy)
	ls := listeners(h)
	issued := time.Now()
	seq, err := NextDeviceListSeq(h.store.Store("v2/test-device"), "seq", issued)
	if err != nil {
		t.Fatalf("NextDeviceListSeq: %v", err)
	}
	devices, err := h.account.SealSingleDeviceList(h.device, seq, issued)
	if err != nil {
		t.Fatal(err)
	}
	if h.clock, err = clock.New(clock.Config{}); err != nil {
		t.Fatal(err)
	}
	h.builder, err = cards.New(cards.Config{
		Account: h.account.Public(), Device: h.device, HsKey: h.device.Handshake().Public(),
		Role: uint32(objects.RoleUser), Flags: CardFlags(prof.Roles), Listeners: ls, Devices: devices,
		Release: "test/0", Visibility: Visibility(false, ls), Clock: h.clock, KV: CardsKV{h.store.Store("v2/node/cards")},
	})
	if err != nil {
		t.Fatalf("card builder: %v", err)
	}
	h.cfg = ComposeConfig{
		Node: node.Config{
			Account: h.account, Device: h.device, Cards: h.builder, Store: h.store, Clock: h.clock, Profile: prof,
		},
		ReachOnly: len(ls) == 0,
		App: app.Config{
			Store: h.store.Store("v2/app"), Mode: app.ModePublic, Version: "test", FileDir: t.TempDir(),
			CallPeer: types.PeerID(h.device.ID()),
		},
	}
	return h
}

func aListener(t *testing.T, h *testHost) cards.Listener {
	t.Helper()
	return cards.Listener{Suite: objects.SuiteNoise3, Host: "203.0.113.7", Port: 4430,
		Mask: h.device.Masking().Public(), Shape: &pb.ShapeProfile{Id: shape.IDDefaultUDP}}
}

// ANDROID-RUN-1 found a phone without the access manager of a node that has no listener: no contact
// link. Both hosts get it from here.
func TestANodeWithoutAListenerIsReachedOnlyThroughItsEntryNode(t *testing.T) {
	h := newHost(t, nil)
	c, err := Compose(h.cfg)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if !c.Runtime.ReachOnly() {
		t.Fatal("a node without a listener is not reach-only: it has no access manager of its own kind")
	}
	if h.builder.Visibility() != cards.Hidden {
		t.Fatalf("a node without a listener has listed cards: %v", h.builder.Visibility())
	}
}

func TestANodeWithAListenerIsNotReachOnly(t *testing.T) {
	h := newHost(t, nil)
	h.cfg.ReachOnly = false
	c, err := Compose(h.cfg)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if c.Runtime.ReachOnly() {
		t.Fatal("a node that says it listens is reach-only")
	}
}

func TestVisibilityIsHiddenByModeOrByNoListener(t *testing.T) {
	h := newHost(t, nil)
	ls := []cards.Listener{aListener(t, h)}
	for name, tc := range map[string]struct {
		hidden    bool
		listeners []cards.Listener
		want      cards.Visibility
	}{
		"public with a listener": {false, ls, cards.Visible},
		"hidden mode":            {true, ls, cards.Hidden},
		"no listener":            {false, nil, cards.Hidden},
		"both":                   {true, nil, cards.Hidden},
	} {
		if got := Visibility(tc.hidden, tc.listeners); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

// The user's country outranks GeoIP from the first moment: a host hands the choice it kept to Compose.
func TestTheCountryChosenEarlierAppliesAtStart(t *testing.T) {
	h := newHost(t, nil)
	h.cfg.Country = "de"
	c, err := Compose(h.cfg)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if cc, src := c.Runtime.OwnCountry(); cc != "DE" || src != node.CountrySet {
		t.Fatalf("OwnCountry = %q %q, want DE set", cc, src)
	}
}

func TestNoChoiceOfCountryLeavesItAutomatic(t *testing.T) {
	h := newHost(t, nil)
	c, err := Compose(h.cfg)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if cc, src := c.Runtime.OwnCountry(); cc != "" || src != node.CountryUnknown {
		t.Fatalf("OwnCountry = %q %q, want unknown", cc, src)
	}
}

// The app layer and the runtime come out joined: the runtime's chat events reach the app, a contact is
// told about a queue, and the app knows the node's own card.
func TestComposeJoinsTheRuntimeAndTheApp(t *testing.T) {
	h := newHost(t, nil)
	c, err := Compose(h.cfg)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if c.App == nil || c.Ref.Get() != c.Runtime || c.IDs == nil || c.Book == nil || c.Convs == nil || c.States == nil {
		t.Fatalf("something is missing: %+v", c)
	}
	if got := ContactNodes(c.App); len(got) != 0 {
		t.Fatalf("a new account has contacts: %v", got)
	}
	if got := MailboxRelays(c.Runtime); len(got) != 0 {
		t.Fatalf("a node that dialed nobody has mailbox relays: %v", got)
	}
	if _, err := c.App.Contacts(); err != nil {
		t.Fatal(err)
	}
	self := h.account.NodeID()
	if got, err := (Directory{Ref: c.Ref, Self: self, Own: [32]byte{1}}).Pub(context.Background(), self); err != nil || got != [32]byte{1} {
		t.Fatalf("the node's own key: %v %v", got, err)
	}
}

// The direct-path fields of both hosts go through Compose into the node's configuration: the features, the punch
// socket and who may learn the address; a host that names nobody gets the app layer's rule, and a host's own question
// stays. The host's chat events are heard after Compose's own.
func TestComposeHandsTheDirectPathFieldsToTheNode(t *testing.T) {
	h := newHost(t, nil)
	var seen node.Config
	punch := &node.PunchSocket{}
	h.cfg.Features = node.AppFeatures()
	h.cfg.PunchNet = punch
	h.cfg.OnConfig = func(c *node.Config) { seen = *c }
	if _, err := Compose(h.cfg); err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if len(seen.Features) != len(node.AppFeatures()) || seen.PunchNet != node.PunchNetwork(punch) {
		t.Fatalf("features %v, punch %v", seen.Features, seen.PunchNet)
	}
	if seen.Direct.Peer == nil || seen.Direct.Peer([32]byte{9}) {
		t.Fatal("with no host question the app layer decides, and a stranger may not learn the address")
	}
	if seen.ChatEvents.Message == nil || seen.ChatEvents.Status == nil || seen.ChatEvents.Control == nil {
		t.Fatal("Compose wires the chat events")
	}
	if seen.ChatIsBlocked == nil || seen.ChatIsBlocked([32]byte{9}) {
		t.Fatal("Compose says who is blocked")
	}
	if seen.ChatIsContact == nil || seen.ChatIsContact([32]byte{9}) {
		t.Fatal("Compose says who is a contact, and a stranger is not")
	}

	h2 := newHost(t, nil)
	h2.cfg.Direct = node.DirectPolicy{Peer: func([32]byte) bool { return true }}
	h2.cfg.OnConfig = func(c *node.Config) { seen = *c }
	if _, err := Compose(h2.cfg); err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if !seen.Direct.Peer([32]byte{9}) {
		t.Fatal("the host's own question is kept")
	}
}

// What the host also wants to hear of the chat is called after Compose's own handlers, each of the three.
func TestComposeCallsTheHostsChatEvents(t *testing.T) {
	h := newHost(t, nil)
	var msg, status, control int
	h.cfg.ChatEvents = chat.Events{
		Message: func(chat.Incoming) error { msg++; return nil },
		Status:  func([16]byte, chat.State) { status++ },
		Control: func([32]byte, *chatpb.Control) { control++ },
	}
	var seen node.Config
	h.cfg.OnConfig = func(c *node.Config) { seen = *c }
	if _, err := Compose(h.cfg); err != nil {
		t.Fatalf("Compose: %v", err)
	}
	seen.ChatEvents.Message(chat.Incoming{})
	seen.ChatEvents.Status([16]byte{7}, chat.State(0))
	seen.ChatEvents.Control([32]byte{3}, &chatpb.Control{})
	if msg != 1 || status != 1 || control != 1 {
		t.Fatalf("the host heard message %d, status %d, control %d times, want 1 each", msg, status, control)
	}
}

// MULTIDEVICE-2B-5: through Compose, the letters of a device link reach a node that waits for a link, and only from the first sender
// (the main device); a node that waits for none, and a second sender, get nothing of it.
func TestComposeTakesLinkLettersOnlyForAWaitingGuestAndItsFirstSender(t *testing.T) {
	h := newHost(t, nil)
	var seen node.Config
	h.cfg.OnConfig = func(c *node.Config) { seen = *c }
	c, err := Compose(h.cfg)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	var n byte
	via := func(from byte) *devlink.Outbox {
		return &devlink.Outbox{Send: func(text string) error {
			n++
			return seen.ChatEvents.Message(chat.Incoming{ID: [16]byte{from, n}, From: [32]byte{from}, Stored: time.Now(),
				Message: &chatpb.PersonalMessageProto{Text: text}})
		}}
	}
	c.App.SetGuestIntroForTest(func(time.Time) ([]byte, error) { return []byte("the link of the guest"), nil })
	var reg devlink.Registry

	// no invitation yet: the letters of the main device are nobody's here
	if c.App.TakeLinkLetter([32]byte{5}, "fogl1|x|0/1|AAAA") {
		t.Fatal("a node that waits for no link took a letter")
	}
	text, err := c.App.GuestBegin()
	if err != nil {
		t.Fatal(err)
	}
	approval, err := reg.Scan(text, via(5), time.Now()) // the main device is the first to write
	if err != nil {
		t.Fatal(err)
	}
	if code, err := c.App.GuestCode(); err != nil || code != approval.Code() {
		t.Fatalf("the letters of the first sender did not arrive: %q %v", code, err)
	}
	if err := c.App.GuestMatched(true); err != nil {
		t.Fatal(err)
	}
	pk := &devlink.Package{Root: bytes.Repeat([]byte{9}, 64), List: []byte("list")}
	if err := approval.Send(via(8), pk, true, time.Now()); err != nil { // the same letters from another sender
		t.Fatal(err)
	}
	if _, ok, _ := c.App.GuestReceive(); ok {
		t.Fatal("letters of a second sender were taken")
	}
}

// A "fogl1" text of a stranger is an ordinary message where nobody waits for it: it goes on to the app (its profile is
// taken), at a node that waits for no link and, at one that waits, from any sender but the first.
func TestComposeLetsAStrangersLinkLookingTextThrough(t *testing.T) {
	h := newHost(t, nil)
	var seen node.Config
	h.cfg.OnConfig = func(c *node.Config) { seen = *c }
	c, err := Compose(h.cfg)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	var n byte
	send := func(from byte) {
		t.Helper()
		n++
		err := seen.ChatEvents.Message(chat.Incoming{ID: [16]byte{from, n}, From: [32]byte{from}, Stored: time.Now(),
			Message: &chatpb.PersonalMessageProto{Text: "fogl1|x|0/1|AAAA", Profile: &chatpb.Profile{Name: "stranger", Version: 1}}})
		if err != nil {
			t.Fatalf("message of %d: %v", from, err)
		}
	}
	send(4)
	if !c.App.EarlyProfileForTest([32]byte{4}) {
		t.Fatal("a node that waits for no link swallowed the text of a stranger")
	}
	c.App.SetGuestIntroForTest(func(time.Time) ([]byte, error) { return []byte("the link of the guest"), nil })
	if _, err := c.App.GuestBegin(); err != nil {
		t.Fatal(err)
	}
	send(5) // the first sender is the main device: its letters are taken, whatever else they carry
	if c.App.EarlyProfileForTest([32]byte{5}) {
		t.Fatal("the letter of the first sender was not taken")
	}
	send(6)
	if !c.App.EarlyProfileForTest([32]byte{6}) {
		t.Fatal("a waiting guest swallowed the text of another sender")
	}
}
