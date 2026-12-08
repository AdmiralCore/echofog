package session_test

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// A session that pushes cards without end gets three taken at once and then one per ten seconds (objects.md §3.6):
// the rest cost no signature check and no write, and the journal says so once a minute.
func TestCardUpdatesOfOneSessionAreLimited(t *testing.T) {
	n := newTestNode(t)
	clock := &fakeClock{t: time.Now()}
	book, err := session.OpenCardBookAt(newMemKV(), clock.Now)
	if err != nil {
		t.Fatal(err)
	}
	var journal bytes.Buffer
	taken, verified := 0, 0
	ctl := session.NewControl(session.ControlConfig{Cards: book, Clock: clock,
		Log:    slog.New(slog.NewTextHandler(&journal, nil)),
		OnCard: func(*objects.Card, objects.AddResult, error) { taken++ }})
	ctl.CountVerifiesForTest(&verified)
	notAfter := uint64(clock.Now().Add(24 * time.Hour).Unix())
	peer := verifyCard(t, n.card(t, objects.ScopePeer, []uint16{handshake.SuiteXK}, 1, notAfter), clock.Now()).DeviceID
	send := ctl.ControlSessionForTest(peer)
	seq := uint64(1)
	flood := func(cards int, step time.Duration) {
		for range cards {
			seq++
			send(frame.Frame{Type: frame.TypeCardUpdate, Payload: n.card(t, objects.ScopePeer, []uint16{handshake.SuiteXK}, seq, notAfter)})
			clock.advance(step)
		}
	}
	expect := func(want int, what string) {
		t.Helper()
		if taken != want || verified != want {
			t.Fatalf("%s: %d cards taken and %d signatures checked, want %d", what, taken, verified, want)
		}
	}
	lines := func() int { return strings.Count(journal.String(), "card updates") }

	flood(100, 0)
	expect(3, "a burst of 100")
	if lines() != 1 {
		t.Fatalf("%d journal lines for one burst", lines())
	}
	flood(100, time.Second) // 100 s more: one in ten seconds
	expect(3+9, "100 more over 100 s")
	if got := lines(); got != 2 {
		t.Fatalf("%d journal lines in 100 s of flood, want one a minute", got)
	}
	clock.advance(time.Hour) // quiet: the allowance is whole again, and no larger
	flood(10, 0)
	expect(3+9+3, "after an hour of quiet")

	// another session of the same node has its own allowance
	other := ctl.ControlSessionForTest(peer)
	seq++
	other(frame.Frame{Type: frame.TypeCardUpdate, Payload: n.card(t, objects.ScopePeer, []uint16{handshake.SuiteXK}, seq, notAfter)})
	expect(3+9+3+1, "another session")
}
