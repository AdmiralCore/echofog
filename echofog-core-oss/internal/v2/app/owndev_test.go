package app_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/secret"
	"github.com/echofog/echofog-core/internal/v2/store"
	"google.golang.org/protobuf/proto"
)

// MULTIDEVICE-3-SYNC: two devices of one account and a contact. What is written on one shows on the other, what is read
// or silenced there is read or silenced here, and a call answered on one stops ringing on the other.

func (f *fakeRuntime) AccountDevices() []node.DeviceInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]node.DeviceInfo(nil), f.devices...)
}

// ownWire is what carries what one device says to the other: SendOwn hands it to the other's chat events as chat/2 would.
type ownWire struct {
	mu    sync.Mutex
	other *chatNode
	node  [32]byte
	dev   [32]byte // this device
	sent  []*chatpb.PersonalMessageProto
	// peerDev is the device the wire leads to; cut, when set, loses a letter on the way.
	peerDev [32]byte
	cut     func(*chatpb.PersonalMessageProto) bool
}

func (w *ownWire) SendOwn(m *chatpb.PersonalMessageProto, _ time.Duration) int {
	w.mu.Lock()
	to := w.other
	w.sent = append(w.sent, m)
	w.mu.Unlock()
	if to == nil {
		return 0
	}
	cp := proto.Clone(m).(*chatpb.PersonalMessageProto)
	_ = to.app.ChatEvents(to.st).Message(chat.Incoming{From: w.node, Device: w.dev, Message: cp})
	return 1
}

// SendOwnTo hands m to the other device when it is the one named, as chat/2 would.
func (w *ownWire) SendOwnTo(dev [32]byte, m *chatpb.PersonalMessageProto, life time.Duration) bool {
	w.mu.Lock()
	cut := w.cut != nil && w.cut(m)
	peerDev := w.peerDev
	w.mu.Unlock()
	if cut || dev != peerDev {
		return false
	}
	return w.SendOwn(m, life) == 1
}

func (w *ownWire) count(prefix string) (n int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, m := range w.sent {
		if strings.HasPrefix(m.GetMetadata(), prefix) {
			n++
		}
	}
	return n
}

// ownChatPort is the chat of a device that has others: the contact's side is chatPort, its own devices are a wire.
type ownChatPort struct {
	*chatPort
	*ownWire
}

func (p ownChatPort) SendCall([32]byte, *chatpb.CallSignal) ([16]byte, error) { return [16]byte{}, nil }
func (p ownChatPort) AskAddress(context.Context, [32]byte)                    {}

type ownPair struct {
	net      *chatNet
	a, a2, b *chatNode
	w, w2    *ownWire
	busy     bool // the second device is in a call
	broken   bool // the log of the second device refuses writes
}

func deviceKey(t *testing.T) (keys.AKey, [32]byte) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k := keys.New(keys.Ed25519, pub)
	return k, k.ID()
}

func newOwnPair(t *testing.T) *ownPair {
	t.Helper()
	k1, id1 := deviceKey(t)
	k2, id2 := deviceKey(t)
	p := &ownPair{w: &ownWire{dev: id1}, w2: &ownWire{dev: id2}}
	chatPairOwn = ownSlots{0: p.w}
	var port1 ownChatPort
	chatPairConfig = func(cfg *app.Config) {
		cfg.Prefs = convsync.NewPrefs(newKV())
		if port1.chatPort == nil { // the first of the pair: the account's first device
			port1 = ownChatPort{cfg.Chat.(*chatPort), p.w}
			cfg.Chat = port1
		}
	}
	t.Cleanup(func() { chatPairOwn, chatPairConfig = nil, nil })
	p.net, p.a, p.b = newChatPair(t)
	chatPairConfig = nil
	p.w.node, p.w2.node = p.a.node, p.a.node
	p.w.peerDev, p.w2.peerDev = id2, id1

	// the second device: the same account, a log, a store and an app of its own
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	sk := secret.New(key)
	ids, err := store.NewIDs(sk)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ids.Close(); sk.Destroy() })
	c := &chatNode{priv: p.a.priv, pub: p.a.pub, node: p.a.node, stKV: newKV(), timers: &timerBox{}}
	c.st = app.NewChatStatesKV(c.stKV)
	c.port = &chatPort{n: p.net, self: c.node}
	c.eng, err = convsync.New(convsync.Config{
		Pub: c.pub, Sign: func(b []byte) ([]byte, error) { return ed25519.Sign(c.priv, b), nil },
		Store: failKV{newKV(), "", &p.broken}, IDs: ids, Net: c.st.Wrap(c.port), Own: p.w2, Dir: p.net, Now: func() time.Time { return testNow },
	})
	if err != nil {
		t.Fatal(err)
	}
	c.rig = newRig(t, app.ModePublic)
	c.cfg = app.Config{
		Chat: ownChatPort{c.port, p.w2}, ReadAfter: c.timers.after,
		Runtime: c.rig.rt, Links: c.rig.ln, Store: c.rig.kv, Clock: clock{}, Self: c.node, Mode: app.ModePublic, Version: "0.3.0",
		Convs: c.eng, States: c.st, Prefs: convsync.NewPrefs(newKV()),
		InCall: func() bool { return p.busy },
		PubOf:  func(ctx context.Context, n [32]byte) ([32]byte, error) { return p.net.Pub(ctx, n) },
	}
	if c.app, err = app.New(c.cfg); err != nil {
		t.Fatal(err)
	}
	p.a2 = c
	p.w.other, p.w2.other = p.a2, p.a
	p.a.rig.rt.devices = []node.DeviceInfo{{Key: k1, This: true}, {Key: k2}}
	p.a2.rig.rt.devices = []node.DeviceInfo{{Key: k2, This: true}, {Key: k1}}
	p.a.befriend(t, p.b)
	p.a2.befriend(t, p.b)
	p.b.befriend(t, p.a)
	return p
}

// fromB sends a message of b, which fan-out brings to both devices.
func (p *ownPair) fromB(t *testing.T, text string) {
	t.Helper()
	if _, err := p.b.app.ChatSend(context.Background(), dm(p.a.nodeHex()), app.SendReq{Text: text}); err != nil {
		t.Fatal(err)
	}
	p.net.mu.Lock()
	var cp []*chatpb.PersonalMessageProto
	for _, l := range p.net.queue {
		if l.from == p.b.node && l.to == p.a.node {
			cp = append(cp, proto.Clone(l.pm).(*chatpb.PersonalMessageProto))
		}
	}
	p.net.mu.Unlock()
	for _, m := range cp {
		p.a2.app.OnIncoming(context.Background(), p.b.node, m)
	}
	p.net.drain(t)
}

func entryOf(t *testing.T, c *chatNode, peer string) app.ConvEntry {
	t.Helper()
	list, err := c.app.Conversations()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range list {
		if e.Ref.ID == peer {
			return e
		}
	}
	return app.ConvEntry{}
}

func TestWhatIWriteShowsOnBothDevices(t *testing.T) {
	p := newOwnPair(t)
	ctx := context.Background()
	m, err := p.a.app.ChatSend(ctx, dm(p.b.nodeHex()), app.SendReq{Text: "привет"})
	if err != nil {
		t.Fatal(err)
	}
	p.net.drain(t)
	page, err := p.a2.app.ChatHistory(ctx, dm(p.b.nodeHex()), "", 20)
	if err != nil || len(page.Messages) != 1 || page.Messages[0].ID != m.ID || !page.Messages[0].Mine {
		t.Fatalf("history on the other device: %+v, %v", page, err)
	}
	// the copy is not a message of its own anywhere
	if l, _ := p.a2.app.Conversations(); len(l) != 1 || l[0].Ref != dm(p.b.nodeHex()) {
		t.Fatalf("chats on the other device: %+v", l)
	}
}

func TestWhatIsReadOnOneDeviceIsReadOnTheOther(t *testing.T) {
	p := newOwnPair(t)
	p.fromB(t, "прочти")
	bh := p.b.nodeHex()
	if u := entryOf(t, p.a2, bh).Unread; u != 1 {
		t.Fatalf("unread on the other device before: %d", u)
	}
	last := entryOf(t, p.a, bh).Last
	if err := p.a.app.ChatMarkRead(context.Background(), dm(bh), last.ID); err != nil {
		t.Fatal(err)
	}
	if u := entryOf(t, p.a2, bh).Unread; u != 0 {
		t.Fatalf("unread on the other device after: %d", u)
	}
	// a burst of marks is one word, then the latest after the pause
	p.fromB(t, "ещё раз")
	p.fromB(t, "и ещё")
	page, err := p.a.app.ChatHistory(context.Background(), dm(bh), "", 20)
	if err != nil {
		t.Fatal(err)
	}
	before := p.w.count("fogsync1:")
	for _, m := range page.Messages {
		if !m.Mine {
			_ = p.a.app.ChatMarkRead(context.Background(), dm(bh), m.ID)
		}
	}
	if n := p.w.count("fogsync1:") - before; n > 1 {
		t.Fatalf("%d words at once", n)
	}
	p.a.timers.fire()
	if u := entryOf(t, p.a2, bh).Unread; u != 0 {
		t.Fatalf("unread after the pause: %d", u)
	}
}

func TestSilenceAndNoticeRulesAreTheSameOnBothDevices(t *testing.T) {
	p := newOwnPair(t)
	p.fromB(t, "тише")
	ref := dm(p.b.nodeHex())
	until := testNow.Add(time.Hour).Unix()
	if err := p.a.app.ChatMuteUntil(ref, until); err != nil {
		t.Fatal(err)
	}
	if got, err := p.a2.app.ChatMutedUntil(ref); err != nil || got != until {
		t.Fatalf("muted until %d, %v", got, err)
	}
	if err := p.a2.app.SetChatNotify(ref, app.NotifyNone); err != nil {
		t.Fatal(err)
	}
	if got, err := p.a.app.ChatNotify(ref); err != nil || got != app.NotifyNone {
		t.Fatalf("rule %q, %v", got, err)
	}
	// neither is passed back: one change is one word
	if p.w.count("fogsync1:") != 1 || p.w2.count("fogsync1:") != 1 {
		t.Fatalf("words %d and %d", p.w.count("fogsync1:"), p.w2.count("fogsync1:"))
	}
}

func TestACallAnsweredOnOneDeviceStopsRingingOnTheOther(t *testing.T) {
	p := newOwnPair(t)
	var mu sync.Mutex
	var seen []app.CallState
	p.a2.app.Ring().Subscribe(func(e app.CallEvent) { mu.Lock(); defer mu.Unlock(); seen = append(seen, e.State) })
	invite := &chatpb.CallSignal{CallId: "call_here", Kind: chatpb.CallKind_CALL_KIND_INVITE, Coordinator: make([]byte, 32)}
	p.a.app.Ring().Handle(p.b.node, invite, testNow)
	p.a2.app.Ring().Handle(p.b.node, invite, testNow)
	start := time.Now()
	if _, err := p.a.app.Ring().Accept("call_here"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || seen[0] != app.CallIncoming || seen[1] != app.CallElsewhere {
		t.Fatalf("states on the other device %v", seen)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("it took %v", d)
	}
	if _, err := p.a2.app.Ring().Accept("call_here"); err == nil {
		t.Fatal("the other device could still answer")
	}
}

// The word that a call was answered may get there before the invitation.
func TestACallAnsweredElsewhereBeforeItArrivesDoesNotRing(t *testing.T) {
	p := newOwnPair(t)
	invite := &chatpb.CallSignal{CallId: "call_late", Kind: chatpb.CallKind_CALL_KIND_INVITE, Coordinator: make([]byte, 32)}
	p.a.app.Ring().Handle(p.b.node, invite, testNow)
	if err := p.a.app.Ring().Decline("call_late"); err != nil {
		t.Fatal(err)
	}
	var rang bool
	p.a2.app.Ring().Subscribe(func(e app.CallEvent) { rang = rang || e.State == app.CallIncoming })
	p.a2.app.Ring().Handle(p.b.node, invite, testNow)
	if rang {
		t.Fatal("it rang")
	}
}

// Only a device of the account's own signed list is heard, and what it says is never shown as a message.
func TestAWordFromADeviceThatIsNotListedIsNotHeard(t *testing.T) {
	p := newOwnPair(t)
	p.fromB(t, "x")
	ref := dm(p.b.nodeHex())
	_, stranger := deviceKey(t)
	words := &ownWire{other: p.a2, node: p.a.node, dev: stranger}
	until := testNow.Add(time.Hour).Unix()
	_ = p.a.app.ChatMuteUntil(ref, until) // to learn the bytes of the word
	_ = p.a2.app.ChatMuteUntil(ref, 0)
	p.w.mu.Lock()
	if len(p.w.sent) == 0 {
		p.w.mu.Unlock()
		t.Fatal("silencing said nothing to the other device")
	}
	word := p.w.sent[len(p.w.sent)-1]
	p.w.mu.Unlock()
	words.SendOwn(word, time.Hour)
	if got, _ := p.a2.app.ChatMutedUntil(ref); got != 0 {
		t.Fatalf("a stranger silenced the chat until %d", got)
	}
	// from the account node by the ordinary way, with no device named, nothing is heard either
	p.a2.app.OnIncoming(context.Background(), p.a.node, word)
	if got, _ := p.a2.app.ChatMutedUntil(ref); got != 0 {
		t.Fatal("a word without a device was taken")
	}
}

// toFirst takes what b has on the way to the account into the first device alone, as a letter into its queue does.
func (p *ownPair) toFirst(t *testing.T) {
	t.Helper()
	p.net.mu.Lock()
	var mine []*chatpb.PersonalMessageProto
	rest := p.net.queue[:0:0]
	for _, l := range p.net.queue {
		if l.from == p.b.node && l.to == p.a.node {
			mine = append(mine, l.pm)
		} else {
			rest = append(rest, l)
		}
	}
	p.net.queue = rest
	p.net.mu.Unlock()
	for _, m := range mine {
		p.a.app.OnIncoming(context.Background(), p.b.node, m)
	}
	p.net.drain(t)
}

// What a contact writes reaches the one device it wrote to; that one passes it to the others (1091b). The same event,
// shown once, and not passed round again.
func TestWhatAContactWritesToOneDeviceShowsOnTheOther(t *testing.T) {
	p := newOwnPair(t)
	ctx := context.Background()
	m, err := p.b.app.ChatSend(ctx, dm(p.a.nodeHex()), app.SendReq{Text: "ответ"})
	if err != nil {
		t.Fatal(err)
	}
	p.toFirst(t)
	for name, c := range map[string]*chatNode{"the one written to": p.a, "the other": p.a2} {
		page, err := c.app.ChatHistory(ctx, dm(p.b.nodeHex()), "", 20)
		if err != nil || len(page.Messages) != 1 || page.Messages[0].ID != m.ID || page.Messages[0].Mine {
			t.Fatalf("history on %s: %+v, %v", name, page, err)
		}
	}
	if n := p.w2.count(convsync.OwnCopyPrefix); n != 0 {
		t.Fatalf("the copy was passed round again %d times", n)
	}
	// both devices get it from the contact itself and copy it to each other: still one message
	p.fromB(t, "всем")
	for _, c := range []*chatNode{p.a, p.a2} {
		if page, err := c.app.ChatHistory(ctx, dm(p.b.nodeHex()), "", 20); err != nil || len(page.Messages) != 2 {
			t.Fatalf("history after both got it: %+v, %v", page, err)
		}
	}
}

// What somebody writes who is not a contact waits where it came, as a request: it is not passed on.
func TestWhatAStrangerWritesIsNotPassedToTheOtherDevices(t *testing.T) {
	p := newOwnPair(t)
	if err := p.a.app.DeleteContact(p.b.nodeHex()); err != nil {
		t.Fatal(err)
	}
	before := p.w.count(convsync.OwnCopyPrefix)
	if _, err := p.b.app.ChatSend(context.Background(), dm(p.a.nodeHex()), app.SendReq{Text: "кто здесь"}); err != nil {
		t.Fatal(err)
	}
	p.toFirst(t)
	if n := p.w.count(convsync.OwnCopyPrefix) - before; n != 0 {
		t.Fatalf("%d copies of a stranger's message", n)
	}
}
