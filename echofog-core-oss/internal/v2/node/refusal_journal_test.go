package node_test

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// lockedBuffer collects the journal lines the accept goroutine writes.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// A background suspension that starts after admit still closes the session with GOAWAY, and it is an
// incoming refusal like the branch before admit: it belongs to the journal as class policy
// (FIRST-RUN-1 point 8: every refusal, by class, with no addresses).
func TestSuspendedAfterAdmitIsLoggedAsPolicy(t *testing.T) {
	var journal lockedBuffer
	logger := slog.New(slog.NewTextHandler(&journal, &slog.HandlerOptions{Level: slog.LevelDebug}))
	q := newCarrierQueue()
	b := newTestNodeWith(t, cards.Visible, true, []carrier.Listener{q}, nil, func(c *node.Config) {
		c.Log = logger
		c.RetryAfter = 7
	})
	a := newTestNode(t, cards.Hidden, false, nil, nil)
	b.start(t)
	a.start(t)

	var once sync.Once
	node.SetBeforeAdd(func(*session.Established) {
		once.Do(func() { _ = b.rt.SetBackground(node.BackgroundSuspended) })
	})
	t.Cleanup(func() { node.SetBeforeAdd(nil) })

	sess, _ := dialTo(t, a, b, q)
	// The session leaves the accepting node's table (the suspended branch forgets it and closes it);
	// the journal line is what this finding is about.
	if !eventually(5*time.Second, func() bool { return node.OpenSessions(b.rt) == 0 }) {
		t.Fatalf("the suspended node kept the session after admit: %v", sess.Err())
	}
	if !eventually(3*time.Second, func() bool {
		return strings.Contains(journal.String(), "class=policy")
	}) {
		t.Fatalf("the refusal after admit is not in the journal:\n%s", journal.String())
	}
	if strings.Contains(journal.String(), "127.0.0.1") {
		t.Errorf("the journal carries an address:\n%s", journal.String())
	}
}
