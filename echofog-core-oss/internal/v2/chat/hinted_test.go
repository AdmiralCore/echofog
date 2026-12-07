package chat

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// A letter that an anchor of the recipient did not take is brought to it later: the other anchor may die, and the
// recipient would never see the letter.

var errAway = errors.New("away")

func (m *anchors) down(q byte, down bool) {
	m.set(func() {
		if down {
			m.refuse[q] = errAway
		} else {
			delete(m.refuse, q)
		}
	})
}

func (m *anchors) asked(q byte) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.tried[q]
}

func TestALetterTheFirstAnchorMissedIsBroughtToIt(t *testing.T) {
	w, a, b, m := away(t)
	m.down(1, true)
	id := w.send(a, b, "first anchor away")
	w.later(a, 0)
	if status(a, id) != StateMailbox || len(m.at(1)) != 0 || len(m.at(2)) != 1 {
		t.Fatalf("at once: %v, %d and %d", status(a, id), len(m.at(1)), len(m.at(2)))
	}
	a.restart0(w, m) // what is owed outlives the sender
	m.down(1, false)
	w.later(a, hintFirst+time.Second)
	if len(m.at(1)) != 1 || !bytes.Equal(m.at(1)[0], m.at(2)[0]) {
		t.Fatalf("the first anchor is back: %d letters there", len(m.at(1)))
	}
	// the second anchor dies with what it holds: the recipient reads the first, once
	if b.svc.Receive(context.Background(), m.at(1)[0]) != chatpb.StatusOK ||
		b.svc.Receive(context.Background(), m.at(2)[0]) != chatpb.StatusDuplicate {
		t.Fatal("the copies are not one letter")
	}
	for range 4 {
		w.later(a, time.Hour)
	}
	if len(m.at(1)) != 1 || len(m.at(2)) != 1 {
		t.Fatalf("deposited again: %d and %d", len(m.at(1)), len(m.at(2)))
	}
}

func TestAnAnchorThatStaysAwayIsAskedEverMoreRarely(t *testing.T) {
	w, a, b, m := away(t)
	m.down(1, true)
	w.send(a, b, "still away")
	w.later(a, 0)
	for range 120 {
		w.later(a, time.Minute)
	}
	// at once, then after 45 s, 90 s, 3, 6, 12 minutes and every 15 after
	if n := m.asked(1); n < 6 || n > 13 {
		t.Fatalf("asked %d times in two hours", n)
	}
}

func TestWhatIsOwedToAnchorsIsBounded(t *testing.T) {
	defer func(a, b int) { maxOwedPerAccount, maxOwed = a, b }(maxOwedPerAccount, maxOwed)
	maxOwedPerAccount, maxOwed = 3, 100
	w, a, b, m := away(t)
	m.down(1, true)
	var ids [][16]byte
	for range 6 {
		ids = append(ids, w.send(a, b, "many"))
		w.later(a, time.Second)
	}
	a.svc.mu.Lock()
	var owing []int
	for i, id := range ids {
		if it := a.svc.items[id]; it != nil && len(it.Owed) > 0 {
			owing = append(owing, i)
		}
	}
	a.svc.mu.Unlock()
	if len(owing) != 3 || owing[0] != 3 {
		t.Fatalf("owing: %v, want the three newest", owing)
	}
}

// The mirror case: the second anchor is away when its turn comes. It is asked again until it takes the letter.
func TestALetterTheSecondAnchorMissedIsBroughtToIt(t *testing.T) {
	w, a, b, m := away(t)
	m.down(2, true)
	w.send(a, b, "second anchor away")
	w.later(a, 0)
	w.later(a, SecondAnchorAfter)
	m.down(2, false)
	w.later(a, mailboxRetry+time.Second)
	if len(m.at(1)) != 1 || len(m.at(2)) != 1 {
		t.Fatalf("%d and %d", len(m.at(1)), len(m.at(2)))
	}
}
