package convsync

import (
	"bytes"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// 1033 (accept): the letters told that a card came are sent aside, once, and keep to one timer.

func parkedWorld(t *testing.T) (*mailWorld, []byte) {
	w := newMailWorld(t, 2)
	w.needCard = true
	w.cardKnown = map[[32]byte]bool{}
	node, hs := bytes.Repeat([]byte{7}, 32), bytes.Repeat([]byte{17}, 32)
	w.setReach(1, node, hs, nil)
	w.publish(0, convlog.Draft{Kind: 200, Body: []byte{1}})
	w.deliver()
	if w.ms[0].eng.WaitingLetters() != 1 {
		t.Fatalf("waiting %d", w.ms[0].eng.WaitingLetters())
	}
	return w, node
}

func TestRetryLettersDoesNotSendInTheCallerAndCoalesces(t *testing.T) {
	w, node := parkedWorld(t)
	var aside []func()
	w.ms[0].eng.cfg.Spawn = func(f func()) { aside = append(aside, f) }
	w.cardKnown[[32]byte(node)] = true
	sent := w.sent
	for i := 0; i < 5; i++ {
		w.ms[0].eng.RetryLetters()
	}
	if w.sent != sent {
		t.Fatal("a letter was sent inside the call that told of the card")
	}
	if len(aside) != 1 {
		t.Fatalf("%d rounds were put aside for five calls", len(aside))
	}
	aside[0]()
	if w.sent != sent+1 || w.ms[0].eng.WaitingLetters() != 0 {
		t.Fatalf("sent %d, waiting %d", w.sent-sent, w.ms[0].eng.WaitingLetters())
	}
}

func TestACardThatIsNotTheOneKeepsOneTimer(t *testing.T) {
	w, _ := parkedWorld(t)
	before := len(w.timers)
	for i := 0; i < 5; i++ {
		w.ms[0].eng.RetryLetters() // some other card came
	}
	if len(w.timers) != before {
		t.Fatalf("timers: %d before, %d after five calls", before, len(w.timers))
	}
	w.pass(30 * time.Minute)
	if n := len(w.timers); n > before {
		t.Fatalf("the chains of retries multiplied: %d timers", n)
	}
}

func TestTheOwnerIsToldOfAWaitingLetterAndOfItsEnd(t *testing.T) {
	w := newMailWorld(t, 2)
	w.needCard = true
	w.cardKnown = map[[32]byte]bool{}
	node, hs := bytes.Repeat([]byte{7}, 32), bytes.Repeat([]byte{17}, 32)
	w.setReach(1, node, hs, nil)
	var began, went, gone []string
	e := w.ms[0].eng
	e.cfg.Waits = func(_ [32]byte, event string) { began = append(began, event) }
	e.cfg.Waited = func(_ [32]byte, event string, sent bool) {
		if sent {
			went = append(went, event)
		} else {
			gone = append(gone, event)
		}
	}
	w.publish(0, convlog.Draft{Kind: 200, Body: []byte{1}})
	w.deliver()
	if len(began) != 1 || began[0] == "" || len(went)+len(gone) != 0 {
		t.Fatalf("began %v went %v gone %v", began, went, gone)
	}
	w.cardKnown[[32]byte(node)] = true
	w.pass(time.Minute)
	if len(went) != 1 || went[0] != began[0] || len(gone) != 0 {
		t.Fatalf("went %v gone %v", went, gone)
	}
	// and one whose time runs out is told of as not sent
	w.cardKnown = map[[32]byte]bool{}
	w.publish(0, convlog.Draft{Kind: 200, Body: []byte{2}})
	w.deliver()
	w.pass(2 * time.Hour)
	if len(began) != 2 || len(gone) != 1 || gone[0] != began[1] {
		t.Fatalf("began %v gone %v", began, gone)
	}
}
