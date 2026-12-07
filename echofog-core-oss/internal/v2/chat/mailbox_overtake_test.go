package chat

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

// Both ends are reached through their mailboxes only. Letters of a lie where b does not fetch for a while, and the talk
// goes on past them: when b takes them at last, the keys of the oldest envelopes are gone. The relay is told to drop
// them and a is told nothing: each must still reach b, once.
func TestLettersInAMailboxThatTheTalkOvertookStillOpen(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	w.down[a.self.Device], w.down[b.self.Device] = true, true
	say := func(from, to *peer, text string) {
		id := w.send(from, to, text)
		w.aSecond(from)
		w.drain(to)
		w.aSecond(to) // the receipt
		w.drain(from)
		if st := status(from, id); st != StateDelivered {
			t.Fatalf("%q: %v", text, st)
		}
	}
	say(a, b, "hello")
	say(b, a, "hello back")

	// more turns with a letter left behind than a session keeps the keys of
	var late [][16]byte
	var aside [][]byte
	for i := range 8 {
		late = append(late, w.send(a, b, fmt.Sprint("late ", i)))
		w.aSecond(a)
		w.mu.Lock()
		aside = append(aside, w.mail[b.self.Node]...)
		w.mail[b.self.Node] = nil
		w.mu.Unlock()
		say(a, b, fmt.Sprint("a letter ", i))
		say(b, a, fmt.Sprint("a reply ", i))
	}
	if len(aside) != len(late) {
		t.Fatalf("%d envelopes left behind, want %d", len(aside), len(late))
	}
	for _, env := range aside {
		if !b.svc.ReceiveItem(context.Background(), env) {
			t.Fatal("the relay is told to keep it")
		}
	}

	for range 72 {
		w.clock.Add(time.Hour)
		w.aSecond(a)
		w.drain(b)
		w.aSecond(b)
		w.drain(a)
	}
	for i, id := range late {
		if n := times(b, fmt.Sprint("late ", i)); n != 1 {
			t.Errorf("late %d shown %d times", i, n)
		}
		if st := status(a, id); st != StateDelivered {
			t.Errorf("late %d: the sender still sees %v", i, st)
		}
	}
}

// byMailbox makes a and b that reach each other through their mailboxes only, with a session both ways.
func byMailbox(t *testing.T) (w *world, a, b *peer, say func(from, to *peer, text string)) {
	t.Helper()
	w = newWorld(t)
	a, b = w.newPeer(), w.newPeer()
	w.down[a.self.Device], w.down[b.self.Device] = true, true
	say = func(from, to *peer, text string) {
		t.Helper()
		id := w.send(from, to, text)
		w.aSecond(from)
		w.drain(to)
		w.aSecond(to)
		w.drain(from)
		if st := status(from, id); st != StateDelivered {
			t.Fatalf("%q: %v", text, st)
		}
	}
	say(a, b, "hello")
	say(b, a, "hello back")
	return w, a, b, say
}

// lose empties the mailbox of p: a mailbox p does not fetch from.
func (w *world) lose(p *peer) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.mail[p.self.Node] = nil
}

// madeAnew counts how often the envelope of id changed since last looked, with what was seen before in seen.
func madeAnew(p *peer, id [16]byte, seen map[string]bool) int {
	if env, _ := envOf(p, id); len(env) > 0 {
		seen[string(env)] = true
	}
	return len(seen) - 1
}

// With no later letter confirmed and no word from the recipient, a letter keeps its envelope: it is just not fetched.
func TestALetterNobodyFetchesKeepsItsEnvelope(t *testing.T) {
	w, a, b, _ := byMailbox(t)
	id := w.send(a, b, "waits")
	w.aSecond(a)
	seen := map[string]bool{}
	madeAnew(a, id, seen)
	for range 72 {
		w.clock.Add(time.Hour)
		w.aSecond(a)
		madeAnew(a, id, seen)
	}
	if n := madeAnew(a, id, seen); n != 0 {
		t.Fatalf("made anew %d times", n)
	}
}

// Later letters are confirmed over and over and this one never: it is made anew at most maxReseals times, and each
// time is written in the journal with its number.
func TestAnOvertakenLetterIsMadeAnewOnlySoOften(t *testing.T) {
	var log lockedLog
	var w *world
	var a, b *peer
	first := true
	w = newWorld(t)
	w.tune = func(sc *ServiceConfig) {
		if first {
			sc.Log, first = slog.New(slog.NewTextHandler(&log, nil)), false
		}
	}
	a, b = w.newPeer(), w.newPeer()
	w.down[a.self.Device], w.down[b.self.Device] = true, true
	say := func(from, to *peer, text string) {
		w.send(from, to, text)
		w.aSecond(from)
		w.drain(to)
		w.aSecond(to)
		w.drain(from)
	}
	say(a, b, "hello")
	say(b, a, "hello back")

	id := w.send(a, b, "never fetched")
	w.aSecond(a)
	w.lose(b)
	seen := map[string]bool{}
	madeAnew(a, id, seen)
	for i := range 16 {
		say(a, b, fmt.Sprint("later ", i))
		w.clock.Add(overtakeWait + time.Minute)
		w.aSecond(a)
		w.lose(b)
		madeAnew(a, id, seen)
	}
	if n := madeAnew(a, id, seen); n != maxReseals {
		t.Fatalf("made anew %d times, want %d", n, maxReseals)
	}
	out := log.String()
	if n := strings.Count(out, "reason=resealed-after-overtake"); n != maxReseals {
		t.Errorf("%d lines in the journal", n)
	}
	if !strings.Contains(out, "attempt=8") {
		t.Error("the number of the attempt is not written")
	}
}

// With no later letter to show the way, a word from the recipient and a day are enough.
func TestAnUnconfirmedLetterIsMadeAnewADayAfterTheRecipientSpoke(t *testing.T) {
	w, a, b, say := byMailbox(t)
	id := w.send(a, b, "lost")
	w.aSecond(a)
	w.lose(b)
	before, _ := envOf(a, id)
	say(b, a, "still here")
	w.clock.Add(silentFor - time.Hour)
	w.aSecond(a)
	if env, _ := envOf(a, id); !bytes.Equal(env, before) {
		t.Fatal("made anew before a day")
	}
	for range 3 {
		w.clock.Add(time.Hour)
		w.aSecond(a)
		w.drain(b)
		w.aSecond(b)
		w.drain(a)
	}
	if st := status(a, id); st != StateDelivered || times(b, "lost") != 1 {
		t.Fatalf("%v, shown %d times", st, times(b, "lost"))
	}
}

// One account gets at most maxOvertaken new envelopes in an hour.
func TestOnlySoManyLettersOfOneAccountAreMadeAnewInAnHour(t *testing.T) {
	w, a, b, say := byMailbox(t)
	before := map[[16]byte][]byte{}
	var ids [][16]byte
	for i := range maxOvertaken + 8 {
		ids = append(ids, w.send(a, b, fmt.Sprint("late ", i)))
	}
	for range 10 {
		w.aSecond(a)
	}
	w.lose(b)
	for _, id := range ids {
		env, _ := envOf(a, id)
		if len(env) == 0 {
			t.Fatal("a letter was not sealed")
		}
		before[id] = env
	}
	say(a, b, "later")
	w.clock.Add(overtakeWait + time.Minute)
	for range 10 {
		w.aSecond(a)
	}
	n := 0
	for _, id := range ids {
		if env, _ := envOf(a, id); !bytes.Equal(env, before[id]) {
			n++
		}
	}
	if n != maxOvertaken {
		t.Fatalf("%d made anew, want %d", n, maxOvertaken)
	}
}

type lockedLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// The receipt of a letter that arrived is lost: the letter is made anew after a later one is confirmed, shown once all
// the same, and its term is that of the first deposit.
func TestALetterWhoseReceiptWasLostIsShownOnceAndKeepsItsTerm(t *testing.T) {
	w, a, b, say := byMailbox(t)
	id := w.send(a, b, "taken")
	w.aSecond(a)
	w.drain(b)
	w.aSecond(b)
	w.lose(a)
	term, _ := a.svc.Expires(id)
	before, _ := envOf(a, id)
	w.clock.Add(time.Hour)
	say(a, b, "later")
	w.clock.Add(overtakeWait + time.Minute)
	w.aSecond(a)
	if env, _ := envOf(a, id); bytes.Equal(env, before) {
		t.Fatal("not made anew")
	}
	if now, _ := a.svc.Expires(id); !now.Equal(term) {
		t.Errorf("the term moved by %v", now.Sub(term))
	}
	w.drain(b)
	w.aSecond(b)
	w.drain(a)
	if st := status(a, id); st != StateDelivered || times(b, "taken") != 1 {
		t.Fatalf("%v, shown %d times", st, times(b, "taken"))
	}
}

// What is never to be made anew by this way: a letter to a device of this account, one confirmed past by another device
// of the recipient, and one past the term of its first deposit.
func TestWhatIsNotMadeAnew(t *testing.T) {
	w, a, b, _ := byMailbox(t)
	s := a.svc
	waiting := func(to, device [32]byte, since time.Time) *item {
		it := &item{ID: [16]byte{byte(len(s.items) + 1), 9}, To: to, Device: device, State: StateMailbox, Env: []byte("sealed"),
			Seq: 1, Since: since.Unix(), Created: since.Unix(), Next: since.Add(30 * 24 * time.Hour).UnixNano()}
		s.mu.Lock()
		s.items[it.ID] = it
		s.mu.Unlock()
		return it
	}
	now := w.clock.Now()
	plain := waiting(b.self.Node, b.self.Device, now)
	own := waiting(a.self.Node, [32]byte{7}, now)
	other := waiting(b.self.Node, [32]byte{8}, now)
	old := waiting(b.self.Node, b.self.Device, now.Add(-mailboxFor))
	s.passed(b.self.Node, b.self.Device, 100)
	s.passed(a.self.Node, [32]byte{7}, 100)
	if other.Passed != 0 {
		t.Error("the receipt of one device counts against another")
	}
	if own.Passed != 0 {
		t.Error("a letter to an own device is watched")
	}
	w.clock.Add(overtakeWait)
	for _, it := range []*item{plain, own, other, old} {
		s.overtaken(it)
	}
	if plain.Env != nil {
		t.Error("the ordinary letter was left as it was")
	}
	if own.Env == nil || other.Env == nil || old.Env == nil {
		t.Errorf("made anew: own %v, other device %v, past its term %v", own.Env == nil, other.Env == nil, old.Env == nil)
	}
}
