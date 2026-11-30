package convsync

import (
	"context"
	"testing"
	"time"
)

// A small group does not depend on its author: a member who gets a fresh event carries it to the
// members it holds a session with (drafts/reach-card.md §7.1). The author reaches one member only.
func TestSmallGroupCarriesAnEventPastItsAuthor(t *testing.T) {
	c := newCluster(t, 4, 4)
	c.rosterOf(4, nil)
	a, b, d, far := c.members[0], c.members[1], c.members[2], c.members[3]
	c.n.cut = func(from, to [32]byte) bool {
		return from == a.a.node && to != b.a.node
	}
	// b holds sessions with a and d, not with far; far and d hold none with each other
	c.live = func(self, peer [32]byte) bool {
		return self == b.a.node && (peer == a.a.node || peer == d.a.node)
	}
	before := c.n.sentBy[b.a.node]
	c.say(0, "через участника")
	c.n.drain(t)

	if !c.texts(2)["через участника"] {
		t.Fatal("d, whom the author cannot reach, did not get the event from b")
	}
	if c.texts(3)["через участника"] {
		t.Fatal("b sent to a member it holds no session with")
	}
	if got := c.n.sentBy[b.a.node] - before; got != 1 {
		t.Fatalf("b sent %d messages, want 1: neither back to the author nor to members without a session", got)
	}
	_ = far
}

// When a session with a member of a shared group comes up, the two compare their logs: what one
// missed while they were apart comes, whoever wrote it.
func TestSessionUpStartsTheComparisonOfLogs(t *testing.T) {
	c := newCluster(t, 3, 3)
	c.rosterOf(3, nil)
	a, b, d := c.members[0], c.members[1], c.members[2]
	c.n.cut = func(from, to [32]byte) bool { return from == d.a.node || to == d.a.node }
	c.say(0, "пока d не было")
	c.n.drain(t)
	if c.texts(2)["пока d не было"] {
		t.Fatal("the stand is wrong")
	}
	c.n.cut = func(from, to [32]byte) bool {
		return (from == a.a.node && to == d.a.node) || (from == d.a.node && to == a.a.node)
	}
	b.e.PeerUp(context.Background(), d.a.pub)
	c.n.drain(t)
	d.e.PeerUp(context.Background(), b.a.pub)
	c.n.drain(t)
	if !c.texts(2)["пока d не было"] {
		t.Fatal("the event did not come when the session came up")
	}
	// a session that flaps does not start a comparison each time
	before := c.n.sentBy[b.a.node]
	for i := 0; i < 10; i++ {
		b.e.PeerUp(context.Background(), d.a.pub)
	}
	if got := c.n.sentBy[b.a.node] - before; got != 0 {
		t.Fatalf("%d comparisons within a minute of the last", got)
	}
	c.clock = c.clock.Add(time.Hour)
}
