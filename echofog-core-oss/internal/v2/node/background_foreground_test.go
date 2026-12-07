package node_test

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// TestRuntimeBackgroundForegroundKeepsSessions: coming back to the front ends nothing. A phone that
// wakes up with a live session to the mailbox keeps it, and the session still answers.
func TestRuntimeBackgroundForegroundKeepsSessions(t *testing.T) {
	t.Parallel()
	q := newCarrierQueue()
	b := newTestNode(t, cards.Visible, true, []carrier.Listener{q}, nil)
	a := newTestNode(t, cards.Hidden, false, nil, nil)
	b.start(t)
	a.start(t)
	s, _ := dialTo(t, a, b, q)

	if err := a.rt.SetBackground(node.BackgroundLimited); err != nil {
		t.Fatalf("SetBackground limited: %v", err)
	}
	if closedWithinS(s, time.Second) {
		t.Fatal("limited closed the only session")
	}
	if err := a.rt.SetBackground(node.BackgroundForeground); err != nil {
		t.Fatalf("SetBackground foreground: %v", err)
	}
	if closedWithinS(s, 2*time.Second) {
		t.Fatal("foreground closed a live session")
	}
}
