package app_test

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// oldChat writes n messages between a and b that the second device never saw.
func oldChat(t *testing.T, p *ownPair, n int) {
	t.Helper()
	ctx := context.Background()
	p.w.other = nil
	defer func() { p.w.other = p.a2 }()
	for i := range n {
		from, to := p.a, p.b
		if i%10 == 1 { // few from b: its letters are rated, and the clock of the tests stands
			from, to = p.b, p.a
		}
		if _, err := from.app.ChatSend(ctx, dm(to.nodeHex()), app.SendReq{Text: "m" + strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
		p.net.drain(t)
	}
}

// pullAll runs the timers of the second device until it asks for nothing more.
func pullAll(p *ownPair) {
	for range 5000 {
		if p.a2.timers.fire() == 0 {
			return
		}
	}
}

func texts(t *testing.T, c *chatNode, peer string) map[string]int {
	t.Helper()
	out := map[string]int{}
	cursor := ""
	for {
		page, err := c.app.ChatHistory(context.Background(), dm(peer), cursor, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range page.Messages {
			out[m.Text]++
		}
		if cursor = page.Next; cursor == "" || len(page.Messages) == 0 {
			return out
		}
	}
}

func checkTexts(t *testing.T, got map[string]int, from, to int) {
	t.Helper()
	if len(got) != to-from {
		t.Fatalf("%d messages, want %d", len(got), to-from)
	}
	for i := from; i < to; i++ {
		if got["m"+strconv.Itoa(i)] != 1 {
			t.Fatalf("message %d is there %d times", i, got["m"+strconv.Itoa(i)])
		}
	}
}

func batches(w *ownWire) (n, biggest int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, m := range w.sent {
		if strings.HasPrefix(m.GetMetadata(), "foghist1:") {
			n++
			biggest = max(biggest, len(m.GetConvSync()))
		}
	}
	return n, biggest
}

func TestANewDeviceGetsTheHistoryOfItsDirectChats(t *testing.T) {
	defer app.SetHistoryLimits(5000, 4<<10)()
	p := newOwnPair(t)
	oldChat(t, p, 2000)
	if n := len(texts(t, p.a2, p.b.nodeHex())); n != 0 {
		t.Fatalf("the new device starts with %d messages", n)
	}
	p.a2.app.HistoryPull()
	pullAll(p)
	checkTexts(t, texts(t, p.a2, p.b.nodeHex()), 0, 2000)
	if n, big := batches(p.w); n < 2 || big > 5<<10 {
		t.Fatalf("%d batches, the biggest %d bytes", n, big)
	}
}

func TestTheHistoryIsOnlyTheNewestEvents(t *testing.T) {
	defer app.SetHistoryLimits(50, 4<<10)()
	p := newOwnPair(t)
	oldChat(t, p, 120)
	p.a2.app.HistoryPull()
	pullAll(p)
	checkTexts(t, texts(t, p.a2, p.b.nodeHex()), 70, 120)
}

// The link breaks in the middle: the next pull goes on from where it stopped, nothing comes twice.
func TestABrokenHistoryPullGoesOnWithoutDuplicates(t *testing.T) {
	defer app.SetHistoryLimits(5000, 2<<10)()
	p := newOwnPair(t)
	oldChat(t, p, 100)
	sent := 0
	p.w.cut = func(m *chatpb.PersonalMessageProto) bool {
		if !strings.HasPrefix(m.GetMetadata(), "foghist1:") {
			return false
		}
		sent++
		return sent > 2
	}
	p.a2.app.HistoryPull()
	for range 4 {
		p.a2.timers.fire()
	}
	part := len(texts(t, p.a2, p.b.nodeHex()))
	if part == 0 || part >= 100 {
		t.Fatalf("%d messages before the break was mended", part)
	}
	first, _ := batches(p.w)
	p.w.cut = nil
	p.a2.app.HistoryPull()
	pullAll(p)
	checkTexts(t, texts(t, p.a2, p.b.nodeHex()), 0, 100)
	// the batches that had come are not sent again
	events := 0
	p.w.mu.Lock()
	for _, m := range p.w.sent {
		events += len(histEvents(t, m))
	}
	p.w.mu.Unlock()
	if events > 100 {
		t.Fatalf("%d events sent for 100 (%d batches before the break)", events, first)
	}
}

func TestADeviceThatIsNotListedGetsNoHistory(t *testing.T) {
	p := newOwnPair(t)
	oldChat(t, p, 10)
	// the first device no longer lists the second
	p.a.rig.rt.devices = p.a.rig.rt.devices[:1]
	p.a2.app.HistoryPull()
	pullAll(p)
	if n, _ := batches(p.w); n != 0 {
		t.Fatalf("%d batches to a device that is not on the list", n)
	}
}

func TestTheHistoryPullWaitsForTheCallToEnd(t *testing.T) {
	p := newOwnPair(t)
	oldChat(t, p, 10)
	p.busy = true
	p.a2.app.HistoryPull()
	p.a2.timers.fire()
	if n := p.w2.count("fogsync1:"); n != 0 {
		t.Fatalf("%d requests during a call", n)
	}
	p.busy = false
	pullAll(p)
	checkTexts(t, texts(t, p.a2, p.b.nodeHex()), 0, 10)
}

// histEvents are the events a batch of history carries.
func histEvents(t *testing.T, m *chatpb.PersonalMessageProto) [][]byte {
	t.Helper()
	if !strings.HasPrefix(m.GetMetadata(), "foghist1:") {
		return nil
	}
	s, err := convlog.DecodeSync(m.GetConvSync())
	if err != nil {
		t.Fatal(err)
	}
	return s.GetEvents().GetEvents()
}

// What a device hands out is bounded in bytes: with the clock standing, no more than the burst.
func TestTheHistoryIsHandedOutNoFasterThanItsRate(t *testing.T) {
	defer app.SetHistoryLimits(5000, 2<<10)()
	defer app.SetHistoryBurst(5 << 10)()
	p := newOwnPair(t)
	oldChat(t, p, 100)
	p.a2.app.HistoryPull()
	for range 20 {
		p.a2.timers.fire()
	}
	if n, _ := batches(p.w); n == 0 || n > 3 {
		t.Fatalf("%d batches of 2 KiB within a burst of 5 KiB", n)
	}
}

// The history a new device gets is not news: nothing of it waits to be read.
func TestTheHistoryOfANewDeviceIsNotUnread(t *testing.T) {
	defer app.SetHistoryLimits(5000, 2<<10)()
	p := newOwnPair(t)
	oldChat(t, p, 60)
	p.a2.app.HistoryPull()
	pullAll(p)
	if e := entryOf(t, p.a2, p.b.nodeHex()); e.Unread != 0 || e.Last == nil {
		t.Fatalf("%d unread of a history just handed over", e.Unread)
	}
}

// sentEvents counts the events of the batches sent from the n-th letter of the wire on.
func sentEvents(t *testing.T, w *ownWire, from int) (n int) {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, m := range w.sent[from:] {
		n += len(histEvents(t, m))
	}
	return n
}

// writeLane writes the messages m<from>..m<to-1> of the first device in a lane of its own.
func writeLane(t *testing.T, p *ownPair, lane byte, from, to int) {
	t.Helper()
	p.a.eng.Log().SetLane(func() []byte { return []byte{lane} })
	p.w.other = nil
	defer func() { p.w.other = p.a2 }()
	for i := from; i < to; i++ {
		if _, err := p.a.app.ChatSend(context.Background(), dm(p.b.nodeHex()), app.SendReq{Text: "m" + strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
		p.net.drain(t)
	}
}

// What the asker holds is not sent again even with the position lost, and the numbers of one lane say nothing of
// another: a second lane starts from 1.
func TestWhatTheAskerHoldsIsNotSentAgain(t *testing.T) {
	defer app.SetHistoryLimits(5000, 2<<10)()
	p := newOwnPair(t)
	writeLane(t, p, 1, 0, 40)
	p.a2.app.HistoryPull()
	pullAll(p)
	checkTexts(t, texts(t, p.a2, p.b.nodeHex()), 0, 40)
	writeLane(t, p, 2, 40, 60)
	if err := p.a2.rig.kv.Put([]byte("history/"+p.b.nodeHex()), nil); err != nil {
		t.Fatal(err)
	}
	p.w.mu.Lock()
	mark := len(p.w.sent)
	p.w.mu.Unlock()
	p.a2.app.HistoryPull()
	pullAll(p)
	checkTexts(t, texts(t, p.a2, p.b.nodeHex()), 0, 60)
	if n := sentEvents(t, p.w, mark); n != 20 {
		t.Fatalf("%d events sent for the 20 that were lacking", n)
	}
}

// A request that names many lanes still goes and is heard.
func TestAChatOfManyLanesIsStillAskedFor(t *testing.T) {
	p := newOwnPair(t)
	for lane := range 15 {
		writeLane(t, p, byte(lane+1), lane, lane+1)
	}
	p.a2.app.HistoryPull()
	pullAll(p)
	writeLane(t, p, 1, 15, 16)
	p.a2.app.HistoryPull()
	pullAll(p)
	checkTexts(t, texts(t, p.a2, p.b.nodeHex()), 0, 16)
}

// A batch nobody asked for is not taken.
func TestAHistoryNobodyAskedForIsNotTaken(t *testing.T) {
	p := newOwnPair(t)
	oldChat(t, p, 10)
	c := p.a.eng.DM(p.b.pub)
	var events [][]byte
	for _, e := range p.a.eng.Log().Window(c, 0, 100, nil) {
		events = append(events, e.Raw)
	}
	body, err := convlog.EncodeSync(&convlog.Sync{M: &convlog.Sync_Events{Events: &convlog.Events{Conv: c.ID[:], Events: events}}})
	if err != nil {
		t.Fatal(err)
	}
	if !p.w.SendOwnTo(p.w2.dev, &chatpb.PersonalMessageProto{ConvSync: body, Metadata: "foghist1:" + p.b.nodeHex() + ":"}, 0) {
		t.Fatal("not sent")
	}
	if n := len(texts(t, p.a2, p.b.nodeHex())); len(events) != 10 || n != 0 {
		t.Fatalf("%d of %d events nobody asked for were taken", n, len(events))
	}
}

// What could not be written down is asked for again: the position does not pass it.
func TestAHistoryThatWasNotWrittenIsAskedForAgain(t *testing.T) {
	defer app.SetHistoryLimits(5000, 2<<10)()
	p := newOwnPair(t)
	oldChat(t, p, 30)
	// the disk fills up while the first batch is on its way
	p.w.cut = func(m *chatpb.PersonalMessageProto) bool {
		p.broken = strings.HasPrefix(m.GetMetadata(), "foghist1:")
		return false
	}
	p.a2.app.HistoryPull()
	p.broken, p.w.cut = false, nil
	if n, _ := batches(p.w); n != 1 {
		t.Fatalf("%d batches came", n)
	}
	if v, err := p.a2.rig.kv.Get([]byte("history/" + p.b.nodeHex())); err == nil && len(v) > 0 {
		t.Fatalf("the position %s was kept for events that were not written", v)
	}
	p.a2.app.HistoryPull()
	pullAll(p)
	checkTexts(t, texts(t, p.a2, p.b.nodeHex()), 0, 30)
}

// A device that does not answer is asked ever more rarely.
func TestADeviceThatDoesNotAnswerIsAskedEverMoreRarely(t *testing.T) {
	p := newOwnPair(t)
	oldChat(t, p, 10)
	p.w2.cut = func(*chatpb.PersonalMessageProto) bool { return true }
	p.a2.app.HistoryPull()
	for range 9 {
		p.a2.timers.fire()
	}
	w := p.a2.timers.waits
	if last, first := w[len(w)-1], w[0]; first != 30*time.Second || last != 32*time.Minute {
		t.Fatalf("waits from %v to %v", first, last)
	}
}

func TestTheHistoryDoesNotGoBackFurtherThanItsWindow(t *testing.T) {
	defer app.SetHistoryWindow(-time.Hour)() // the clock of the tests stands: nothing is recent enough
	p := newOwnPair(t)
	oldChat(t, p, 10)
	p.a2.app.HistoryPull()
	pullAll(p)
	if n := len(texts(t, p.a2, p.b.nodeHex())); n != 0 {
		t.Fatalf("%d messages older than the window", n)
	}
}

// Both sides of a chat have used every lane there is: the request is long and still goes.
func TestAChatOfEveryLaneOfBothSidesIsStillAskedFor(t *testing.T) {
	p := newOwnPair(t)
	n := 0
	say := func(from, to *chatNode, lane byte) {
		t.Helper()
		from.eng.Log().SetLane(func() []byte { return []byte{lane} })
		p.w.other = nil
		defer func() { p.w.other = p.a2 }()
		if _, err := from.app.ChatSend(context.Background(), dm(to.nodeHex()), app.SendReq{Text: "m" + strconv.Itoa(n)}); err != nil {
			t.Fatal(err)
		}
		p.net.drain(t)
		n++
	}
	for lane := byte(1); lane <= 63; lane++ {
		say(p.a, p.b, lane)
		if lane%2 == 0 { // the letters of a contact are rated and the clock of the tests stands
			say(p.b, p.a, lane)
		}
	}
	p.a2.app.HistoryPull()
	pullAll(p)
	say(p.a, p.b, 1)
	p.a2.app.HistoryPull()
	pullAll(p)
	checkTexts(t, texts(t, p.a2, p.b.nodeHex()), 0, n)
}
