package chat

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

func (w *world) aSecond(p *peer) {
	w.clock.Add(time.Second)
	w.pass(p, 10*time.Second)
	p.svc.Wait()
}

func envOf(p *peer, id [16]byte) (env []byte, init bool) {
	p.svc.mu.Lock()
	defer p.svc.mu.Unlock()
	if it := p.svc.items[id]; it != nil {
		return bytes.Clone(it.Env), it.Init
	}
	return nil, false
}

func times(p *peer, text string) (n int) {
	for _, s := range p.texts() {
		if s == text {
			n++
		}
	}
	return n
}

// A letter that could not go while the talk went on is sealed with a key the other end no longer keeps: it must still
// arrive, once, and the old copy of it must not be shown beside it.
func TestALetterThatTheTalkOvertookStillOpensOnce(t *testing.T) {
	w, a, b, l := racing(t)
	established(t, w, a, b, l)
	w.mailDown = true
	var late [][16]byte
	for i := range 8 {
		l.mu.Lock()
		l.holdNext, l.holding = true, true
		l.mu.Unlock()
		late = append(late, w.send(a, b, fmt.Sprint("late ", i)))
		w.aSecond(a)
		id := w.send(a, b, "a letter")
		w.aSecond(a)
		re := w.send(b, a, "a reply")
		w.aSecond(b)
		if status(a, id) != StateDelivered || status(b, re) != StateDelivered {
			t.Fatalf("turn %d: %v, %v", i, status(a, id), status(b, re))
		}
	}
	l.mu.Lock()
	l.holding = false
	if len(l.held) != len(late) {
		t.Errorf("%d envelopes kept back, want %d", len(l.held), len(late))
	}
	old := slices.Clone(l.held)
	l.mu.Unlock()
	for range 20 {
		w.clock.Add(time.Minute)
		w.aSecond(a)
	}
	for i, id := range late {
		if st := status(a, id); st != StateDelivered {
			t.Errorf("late %d: %v", i, st)
		}
	}
	// the copies of before, as a mailbox hands them out afterwards
	for _, env := range old {
		b.svc.receive(context.Background(), env, 0)
	}
	for i := range late {
		if n := times(b, fmt.Sprint("late ", i)); n != 1 {
			t.Errorf("late %d shown %d times", i, n)
		}
	}
}

// The same letter in a new envelope is the same letter: the recipient who did take it shows it once.
func TestALetterSealedAnewIsNotShownTwice(t *testing.T) {
	w, a, b, l := racing(t)
	established(t, w, a, b, l)
	w.mailDown = true
	l.mu.Lock()
	l.lie = true
	l.mu.Unlock()
	id := w.send(a, b, "once")
	w.aSecond(a)
	first, _ := envOf(a, id)
	if first != nil {
		t.Fatal("a refused letter kept its envelope")
	}
	l.mu.Lock()
	l.lie = false
	l.mu.Unlock()
	for range 3 {
		w.clock.Add(time.Minute)
		w.aSecond(a)
	}
	if st := status(a, id); st != StateDelivered {
		t.Fatalf("the letter: %v", st)
	}
	if n := times(b, "once"); n != 1 {
		t.Fatalf("shown %d times", n)
	}
}

// An envelope that starts the session is sent again as it is.
func TestARefusedStartOfASessionKeepsItsEnvelope(t *testing.T) {
	w, a, b, l := racing(t)
	w.mailDown = true
	refused := chatpb.StatusRefused
	l.open[b.self.Device], l.answer = true, &refused
	id := w.send(a, b, "first")
	w.aSecond(a)
	before, init := envOf(a, id)
	if !init || len(before) == 0 {
		t.Fatalf("no start was made: init=%v, %d bytes", init, len(before))
	}
	w.clock.Add(time.Minute)
	w.aSecond(a)
	if after, _ := envOf(a, id); !bytes.Equal(before, after) {
		t.Fatal("the start of the session was sealed anew")
	}
}

// Each new envelope takes a key of the chain, and the other end follows only so far: a letter that is refused for good
// is not sealed anew without end.
func TestALetterRefusedForGoodIsSealedAnewOnlySoOften(t *testing.T) {
	w, a, b, l := racing(t)
	established(t, w, a, b, l)
	w.mailDown = true
	refused := chatpb.StatusRefused
	l.mu.Lock()
	l.answer = &refused
	l.mu.Unlock()
	id := w.send(a, b, "never")
	var last []byte
	for range 40 {
		w.clock.Add(time.Hour)
		w.aSecond(a)
		if env, _ := envOf(a, id); len(env) > 0 {
			last = env
		}
	}
	env, _ := envOf(a, id)
	if len(env) == 0 || !bytes.Equal(env, last) {
		t.Fatal("still sealed anew after forty refusals")
	}
}
