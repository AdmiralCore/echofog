package node_test

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/node"
)

// A contact that was blocked or removed is not dialed again, though it answered on this network a moment ago.
func TestLANDoesNotDialWhoIsNoContactAnyMore(t *testing.T) {
	t.Parallel()
	p := newLANPair(t)
	both := func(n int) func() bool {
		return func() bool {
			return (node.OpenSessions(p.a.rt) > 0) == (n > 0) && (node.OpenSessions(p.b.rt) > 0) == (n > 0)
		}
	}
	waitFor(t, 45*time.Second, "a session over the local address", both(1))

	p.unlisted.Store(true)
	time.Sleep(6 * time.Second) // the directory of the feature is read again every 5 s
	before := len(p.da.hosts()) + len(p.db.hosts())
	for _, n := range []*testNode{p.a, p.b} {
		for _, est := range node.TableSessions(n.rt) {
			_ = est.Session.Close()
		}
	}
	time.Sleep(10 * time.Second) // past the wait of the higher ID and two retries
	if after := len(p.da.hosts()) + len(p.db.hosts()); after != before {
		t.Fatalf("%d dials of a device that is no contact any more", after-before)
	}
}
