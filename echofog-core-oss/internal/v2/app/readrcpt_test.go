package app_test

import (
	"context"
	"encoding/hex"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// ---- "read" in a direct chat (READ-RCPT-1) ---------------------------------------------------------------------

type timerBox struct {
	mu    sync.Mutex
	waits []time.Duration
	fns   []func()
}

func (b *timerBox) after(d time.Duration, fn func()) (stop func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	i := len(b.fns)
	b.waits, b.fns = append(b.waits, d), append(b.fns, fn)
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.fns[i] = nil
	}
}

// fire runs the timers that are still armed and tells how many there were.
func (b *timerBox) fire() (n int) {
	b.mu.Lock()
	var run []func()
	for i, f := range b.fns {
		if f != nil {
			run = append(run, f)
			b.fns[i] = nil
		}
	}
	b.mu.Unlock()
	for _, f := range run {
		f()
	}
	return len(run)
}

// run delivers everything as the runtime does: controls to OnControl, the rest to OnIncoming, and a
// message that arrived is confirmed to its sender. It returns the read receipts that went over the wire.
func (n *chatNet) run(t *testing.T) (reads []letter) {
	t.Helper()
	for i := 0; i < 10000; i++ {
		n.mu.Lock()
		if len(n.queue) == 0 {
			n.mu.Unlock()
			return reads
		}
		l := n.queue[0]
		n.queue = n.queue[1:]
		src, dst := n.nodes[l.from], n.nodes[l.to]
		n.mu.Unlock()
		if dst == nil {
			continue
		}
		if c := l.pm.GetControl(); c != nil {
			if c.GetRead() != nil {
				reads = append(reads, l)
			}
			dst.app.OnControl(l.from, c)
			continue
		}
		dst.app.OnIncoming(context.Background(), l.from, l.pm)
		raw, _ := hex.DecodeString(l.pm.GetId())
		var id [16]byte
		copy(id[:], raw)
		src.st.OnStatus(id, chat.StateDelivered)
	}
	t.Fatal("the network never went quiet")
	return nil
}

func friends(t *testing.T) (*chatNet, *chatNode, *chatNode) {
	t.Helper()
	net, a, b := newChatPair(t)
	a.befriend(t, b)
	b.befriend(t, a)
	net.run(t)
	return net, a, b
}

func (c *chatNode) say(t *testing.T, to *chatNode, text string) convlog.Message {
	t.Helper()
	m, err := c.app.ChatSend(context.Background(), dm(to.nodeHex()), app.SendReq{Text: text})
	if err != nil {
		t.Fatalf("ChatSend: %v", err)
	}
	return m
}

func (c *chatNode) read(t *testing.T, from *chatNode, id string) {
	t.Helper()
	if err := c.app.ChatMarkRead(context.Background(), dm(from.nodeHex()), id); err != nil {
		t.Fatalf("ChatMarkRead: %v", err)
	}
}

func (c *chatNode) stateOf(t *testing.T, a *app.App, to *chatNode, id string) string {
	t.Helper()
	m, err := a.ChatMessage(context.Background(), dm(to.nodeHex()), id)
	if err != nil {
		t.Fatalf("ChatMessage: %v", err)
	}
	return m.State
}

func (c *chatNode) wantState(t *testing.T, to *chatNode, id, want string) {
	t.Helper()
	if got := c.stateOf(t, c.app, to, id); got != want {
		t.Fatalf("state %q, want %q", got, want)
	}
}

func readControl(ids ...[]byte) *chatpb.Control {
	return &chatpb.Control{Kind: &chatpb.Control_Read{Read: &chatpb.Receipt{Ids: ids}}}
}

func TestAReadReceiptMarksTheAuthorsMessagesRead(t *testing.T) {
	net, a, b := friends(t)
	m1 := a.say(t, b, "раз")
	m2 := a.say(t, b, "два")
	net.run(t)
	a.wantState(t, b, m2.ID, app.StateDelivered)

	var mu sync.Mutex
	shown := map[string]string{}
	defer a.app.SubscribeChats(func(c app.ConvChange) {
		mu.Lock()
		defer mu.Unlock()
		for _, m := range c.Messages {
			shown[m.ID] = m.State
		}
	})()
	b.read(t, a, m2.ID)
	if reads := net.run(t); len(reads) != 1 || len(reads[0].pm.GetControl().GetRead().GetIds()) != 1 {
		t.Fatalf("read receipts on the wire: %d", len(reads))
	}
	a.wantState(t, b, m1.ID, app.StateRead) // read up to m2
	a.wantState(t, b, m2.ID, app.StateRead)
	mu.Lock()
	defer mu.Unlock()
	if shown[m1.ID] != app.StateRead || shown[m2.ID] != app.StateRead {
		t.Fatalf("the window was not told: %v", shown)
	}
}

func TestALaterMessageStaysUnread(t *testing.T) {
	net, a, b := friends(t)
	m1 := a.say(t, b, "раз")
	net.run(t)
	b.read(t, a, m1.ID)
	m2 := a.say(t, b, "два")
	net.run(t)
	a.wantState(t, b, m1.ID, app.StateRead)
	a.wantState(t, b, m2.ID, app.StateDelivered)
}

// The reader marks the newest message of the chat, which may be an own one: the receipt names the newest
// message of the peer before it.
func TestMarkingAnOwnMessageReadNamesThePeersOne(t *testing.T) {
	net, a, b := friends(t)
	m1 := a.say(t, b, "вопрос")
	net.run(t)
	own := b.say(t, a, "ответ")
	net.run(t)
	b.read(t, a, own.ID)
	net.run(t)
	a.wantState(t, b, m1.ID, app.StateRead)
}

// At most one receipt per chat in two seconds, and it names the latest position only.
func TestReadReceiptsAreRateLimited(t *testing.T) {
	net, a, b := friends(t)
	var ms []convlog.Message
	for _, s := range []string{"1", "2", "3"} {
		ms = append(ms, a.say(t, b, s))
	}
	net.run(t)
	b.read(t, a, ms[0].ID)
	if n := len(net.run(t)); n != 1 {
		t.Fatalf("the first reading sent %d receipts", n)
	}
	b.read(t, a, ms[1].ID)
	b.read(t, a, ms[2].ID)
	if n := len(net.run(t)); n != 0 {
		t.Fatalf("%d receipts inside the pause", n)
	}
	b.timers.mu.Lock()
	waits := append([]time.Duration(nil), b.timers.waits...)
	b.timers.mu.Unlock()
	if len(waits) != 1 || waits[0] != 2*time.Second {
		t.Fatalf("timers %v, want one of 2s", waits)
	}
	a.wantState(t, b, ms[2].ID, app.StateDelivered)
	b.timers.fire()
	if n := len(net.run(t)); n != 1 {
		t.Fatalf("%d receipts after the pause", n)
	}
	a.wantState(t, b, ms[1].ID, app.StateRead)
	a.wantState(t, b, ms[2].ID, app.StateRead)
	b.read(t, a, ms[2].ID) // nothing new
	b.read(t, a, ms[0].ID) // and an older position
	if n := len(net.run(t)) + b.timers.fire(); n != 0 {
		t.Fatalf("a position already told was sent again (%d)", n)
	}
}

func TestStopDropsAWaitingReadReceipt(t *testing.T) {
	net, a, b := friends(t)
	m1 := a.say(t, b, "1")
	m2 := a.say(t, b, "2")
	net.run(t)
	if err := b.app.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	b.read(t, a, m1.ID)
	b.read(t, a, m2.ID)
	net.run(t)
	if err := b.app.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := b.timers.fire() + len(net.run(t)); n != 0 {
		t.Fatalf("a receipt outlived Stop (%d)", n)
	}
}

func TestReadSurvivesARestartOfTheAuthor(t *testing.T) {
	net, a, b := friends(t)
	m1 := a.say(t, b, "раз")
	m2 := a.say(t, b, "два")
	net.run(t)
	b.read(t, a, m1.ID)
	reads := net.run(t)
	if len(reads) != 1 {
		t.Fatalf("%d receipts", len(reads))
	}
	again := func() *app.App {
		cfg := a.cfg
		cfg.States = app.NewChatStatesKV(a.stKV)
		x, err := app.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	x := again()
	if got := a.stateOf(t, x, b, m1.ID); got != app.StateRead {
		t.Fatalf("after a restart: %q", got)
	}
	// a receipt that comes only after the restart still finds its message
	b.read(t, a, m2.ID)
	b.timers.fire()
	n := net
	n.mu.Lock()
	if len(n.queue) != 1 {
		n.mu.Unlock()
		t.Fatalf("%d letters waiting", len(n.queue))
	}
	l := n.queue[0]
	n.queue = nil
	n.mu.Unlock()
	x.OnControl(l.from, l.pm.GetControl())
	if got := a.stateOf(t, again(), b, m2.ID); got != app.StateRead {
		t.Fatalf("a receipt after a restart: %q", got)
	}
}

func TestReadReceiptsCanBeTurnedOff(t *testing.T) {
	net, a, b := friends(t)
	if !a.app.ReadReceipts() || !b.app.ReadReceipts() {
		t.Fatal("read receipts are on by default")
	}
	m1 := a.say(t, b, "раз")
	net.run(t)

	if err := b.app.SetReadReceipts(false); err != nil {
		t.Fatal(err)
	}
	b.read(t, a, m1.ID)
	if n := len(net.run(t)) + b.timers.fire(); n != 0 {
		t.Fatalf("sent with the setting off (%d)", n)
	}
	if err := b.app.SetReadReceipts(true); err != nil {
		t.Fatal(err)
	}
	b.read(t, a, m1.ID)
	net.run(t)
	a.wantState(t, b, m1.ID, app.StateRead)

	// off at the author: what others read is not shown, and nothing new is taken
	if err := a.app.SetReadReceipts(false); err != nil {
		t.Fatal(err)
	}
	a.wantState(t, b, m1.ID, app.StateDelivered)
	m2 := a.say(t, b, "два")
	net.run(t)
	b.read(t, a, m2.ID)
	b.timers.fire()
	net.run(t)
	x, err := app.New(a.cfg) // the setting is kept
	if err != nil {
		t.Fatal(err)
	}
	if x.ReadReceipts() {
		t.Fatal("the setting did not survive")
	}
	if err := a.app.SetReadReceipts(true); err != nil {
		t.Fatal(err)
	}
	a.wantState(t, b, m1.ID, app.StateRead)
	a.wantState(t, b, m2.ID, app.StateDelivered)
}

func TestNoReadReceiptToAStrangerOrABlockedContact(t *testing.T) {
	net, a, b := newChatPair(t)
	a.befriend(t, b) // b did not add a: a message request tells nothing
	m := a.say(t, b, "здравствуйте")
	net.run(t)
	b.read(t, a, m.ID)
	if n := len(net.run(t)); n != 0 {
		t.Fatalf("%d receipts to a stranger", n)
	}
	b.befriend(t, a)
	m = a.say(t, b, "ещё раз") // came from a contact: it could be told
	net.run(t)
	if err := b.app.Block(a.nodeHex()); err != nil {
		t.Fatal(err)
	}
	b.read(t, a, m.ID)
	if n := len(net.run(t)); n != 0 {
		t.Fatalf("%d receipts to a blocked contact", n)
	}
}

func TestAReadReceiptCountsOnlyFromTheRecipient(t *testing.T) {
	net, a, b := friends(t)
	m := a.say(t, b, "для b")
	net.run(t)
	b.read(t, a, m.ID)
	n := net
	n.mu.Lock()
	l := n.queue[0]
	n.queue = nil
	n.mu.Unlock()
	ids := l.pm.GetControl().GetRead().GetIds()

	other := [32]byte{7}
	a.app.OnControl(other, readControl(ids...))
	a.app.OnControl(b.node, readControl(make([]byte, 16), []byte("short")))
	a.wantState(t, b, m.ID, app.StateDelivered)
	if err := a.app.Block(b.nodeHex()); err != nil {
		t.Fatal(err)
	}
	a.app.OnControl(b.node, readControl(ids...))
	a.wantState(t, b, m.ID, app.StateDelivered)
}

// A window is told of every new state of an own message, once, without reading the chat again.
func TestStateChangesAreToldToSubscribers(t *testing.T) {
	net, a, b := friends(t)
	var mu sync.Mutex
	var got []app.MessageState
	cancel := a.app.SubscribeStates(func(s app.MessageState) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, s)
	})
	m := a.say(t, b, "раз")
	id := a.port.last
	a.st.OnStatus(id, chat.StateMailbox)
	a.st.OnStatus(id, chat.StateMailbox) // nothing new
	net.run(t)                           // delivered
	b.read(t, a, m.ID)
	net.run(t)
	want := []app.MessageState{{Peer: b.node, ID: m.ID, State: app.StateRelayed}, {Peer: b.node, ID: m.ID, State: app.StateDelivered},
		{Peer: b.node, ID: m.ID, State: app.StateRead}}
	mu.Lock()
	if !slices.Equal(got, want) {
		t.Fatalf("told %+v, want %+v", got, want)
	}
	got = nil
	mu.Unlock()
	cancel()
	a.say(t, b, "два")
	net.run(t)
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 0 {
		t.Fatalf("told after cancel: %+v", got)
	}
}

// The phone watches the tracker (E19-2f): it hears "read" like the window, and with the setting off it does not.
func TestWatchHearsReadUnlessTurnedOff(t *testing.T) {
	net, a, b := friends(t)
	var mu sync.Mutex
	var got []string
	defer a.st.Watch(func(event, state string) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, event+" "+state)
	})()
	m1 := a.say(t, b, "раз")
	net.run(t)
	b.read(t, a, m1.ID)
	net.run(t)
	mu.Lock()
	if want := []string{m1.ID + " " + app.StateDelivered, m1.ID + " " + app.StateRead}; !slices.Equal(got, want) {
		t.Fatalf("watched %v, want %v", got, want)
	}
	got = nil
	mu.Unlock()
	if err := a.app.SetReadReceipts(false); err != nil {
		t.Fatal(err)
	}
	m2 := a.say(t, b, "два")
	net.run(t)
	b.read(t, a, m2.ID)
	b.timers.fire()
	if n := len(net.run(t)); n != 1 {
		t.Fatalf("%d receipts from the reader, want 1", n)
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []string{m2.ID + " " + app.StateDelivered}; !slices.Equal(got, want) {
		t.Fatalf("watched with the setting off %v, want %v", got, want)
	}
}
