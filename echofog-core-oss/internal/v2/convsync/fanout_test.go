package convsync

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

type spaceSpy struct {
	Net
	mu    sync.Mutex
	space map[[32]byte]int
	plain map[[32]byte]int
}

func (s *spaceSpy) Send(ctx context.Context, to [32]byte, m *chatpb.PersonalMessageProto) error {
	s.mu.Lock()
	s.plain[to]++
	s.mu.Unlock()
	return s.Net.Send(ctx, to, m)
}

func (s *spaceSpy) SendSpace(ctx context.Context, to [32]byte, m *chatpb.PersonalMessageProto) error {
	s.mu.Lock()
	s.space[to]++
	s.mu.Unlock()
	return s.Net.Send(ctx, to, m)
}

// What goes about a space to a member with a session takes the short way; to the others the
// ordinary one.
func TestAMemberWithASessionIsWrittenByTheShortWay(t *testing.T) {
	c := newCluster(t, 3, 3)
	here, away := c.members[1].a.node, c.members[2].a.node
	c.live = func(_, peer [32]byte) bool { return peer == here }
	c.rosterOf(3, nil)
	spy := &spaceSpy{Net: c.members[0].e.cfg.Net, space: map[[32]byte]int{}, plain: map[[32]byte]int{}}
	c.members[0].e.cfg.Net = spy
	c.say(0, "short")
	if spy.space[here] == 0 || spy.plain[here] != 0 || spy.space[away] != 0 || spy.plain[away] == 0 {
		t.Fatalf("here %d short %d plain, away %d short %d plain", spy.space[here], spy.plain[here], spy.space[away], spy.plain[away])
	}
}

type hungLetters struct{ stop chan struct{} }

func (h hungLetters) SendMember(ctx context.Context, _ chat.MemberAddress, _ *chatpb.PersonalMessageProto) error {
	select {
	case <-h.stop:
	case <-ctx.Done():
	}
	return context.Canceled
}

type countNet struct {
	mu sync.Mutex
	to map[[32]byte]bool
}

func (n *countNet) Send(_ context.Context, to [32]byte, _ *chatpb.PersonalMessageProto) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.to[to] = true
	return nil
}

// Letters to those who are away, however long they hang, hold neither the author nor the members
// with a session.
func TestLivingMembersDoNotWaitForTheLettersOfThoseAway(t *testing.T) {
	w := newMailWorld(t, 26)
	live := map[[32]byte]bool{}
	for _, m := range w.ms[1:6] {
		live[NodeOf(m.pub)] = true
	}
	stop := make(chan struct{})
	net := &countNet{to: map[[32]byte]bool{}}
	e := w.ms[0].eng
	e.cfg.Net, e.cfg.Letters, e.cfg.Spawn = net, hungLetters{stop}, nil
	e.cfg.Live = func(n [32]byte) bool { return live[n] }
	t.Cleanup(func() { close(stop) })
	raw, _, err := e.Log().AppendMessage(w.group, "now", 0, "", convlog.EventID{}, convlog.EventID{})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- e.Publish(context.Background(), w.group, raw) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Publish waits for the letters")
	}
	net.mu.Lock()
	defer net.mu.Unlock()
	if len(net.to) != len(live) {
		t.Fatalf("%d of %d members with a session were written to", len(net.to), len(live))
	}
}

// In a large group the pushes in full go to members with a session.
func TestTheFewPushesOfALargeGroupGoToMembersWithASession(t *testing.T) {
	c := newCluster(t, 200, 200)
	index := map[[32]byte]int{}
	for i, m := range c.members {
		index[m.a.node] = i
	}
	c.live = func(_, peer [32]byte) bool { return index[peer] < 100 }
	c.rosterOf(200, nil)
	c.catchUp(200)
	c.advance(time.Minute)
	for k := 0; k < 4; k++ {
		sent := c.watch()
		c.say(0, "to the few")
		pushed := 0
		c.n.mu.Lock()
		for _, w := range *sent {
			if w.from == 0 && len(w.event) > 0 {
				pushed++
				if w.to >= 100 {
					t.Errorf("pushed to %d, who has no session", w.to)
				}
			}
		}
		c.n.mu.Unlock()
		if pushed != MaxFanout {
			t.Fatalf("%d pushes", pushed)
		}
		c.n.drain(t)
		c.advance(time.Minute)
	}
}

// A push that was lost is made good by those who hold the event, with every window closed.
func TestALostPushComesWithinTenSecondsWithTheWindowClosed(t *testing.T) {
	c := newCluster(t, 51, 51)
	c.live = func(a, b [32]byte) bool { return a != b }
	c.rosterOf(51, nil)
	c.catchUp(51)
	c.advance(time.Minute)
	lost := func(to [32]byte) bool {
		for _, m := range c.members[1:11] {
			if bytes.Equal(m.a.node[:], to[:]) {
				return true
			}
		}
		return false
	}
	start := c.now
	c.n.cut = func(_, to [32]byte) bool { return c.now.Equal(start) && lost(to) }
	c.say(0, "lost on the way")
	c.advance(time.Millisecond)
	if got := c.holding(51, "lost on the way"); got != 41 {
		t.Fatalf("%d of 51 have it after the push", got)
	}
	c.advance(10 * time.Second)
	if got := c.holding(51, "lost on the way"); got != 51 {
		t.Fatalf("after ten seconds %d of 51 have it", got)
	}
}

// with five members and the author gone, each holder has just the PassOn others to tell, so all of
// them are told: nothing is left to chance.
func TestThoseWhoTookAPushAnnounceItWhenTheAuthorIsGone(t *testing.T) {
	c := newCluster(t, 5, 5)
	c.live = func(a, b [32]byte) bool { return a != b }
	c.rosterOf(5, nil)
	c.catchUp(5)
	c.advance(activeFor + time.Minute)
	author, lost := c.members[0].a.node, c.members[4].a.node
	start := c.now
	c.n.cut = func(_, to [32]byte) bool { return c.now.Equal(start) && to == lost }
	c.say(0, "and then gone")
	c.advance(time.Millisecond)
	if c.texts(4)["and then gone"] {
		t.Fatal("the push to the last member was not lost")
	}
	c.live = func(a, b [32]byte) bool { return a != b && a != author && b != author }
	c.n.cut = func(from, to [32]byte) bool { return from == author || to == author }
	c.advance(10 * time.Second)
	if !c.texts(4)["and then gone"] {
		t.Fatal("the event did not come within ten seconds without its author")
	}
}

// A holder announces an event it took from a push in one cycle of two rounds; who fetched it after
// an announcement does not announce it, or every announcement would breed more.
func TestAnEventFetchedAfterAnAnnouncementIsNotAnnouncedAgain(t *testing.T) {
	c := newCluster(t, 12, 12)
	c.live = func(a, b [32]byte) bool { return a != b }
	c.rosterOf(12, nil)
	c.catchUp(12)
	c.advance(activeFor + time.Minute)
	index := map[[32]byte]int{}
	for i, m := range c.members {
		index[m.a.node] = i
	}
	start := c.now
	c.n.cut = func(_, to [32]byte) bool { return c.now.Equal(start) && index[to] >= 9 }
	sent := c.watch()
	c.say(0, "no avalanche")
	c.advance(time.Minute)
	if got := c.holding(12, "no avalanche"); got != 12 {
		t.Fatalf("%d of 12 have it", got)
	}
	told, holders := map[[2]int]int{}, map[int]bool{}
	for _, w := range *sent {
		if w.news == nil {
			continue
		}
		if w.from >= 9 {
			t.Fatalf("member %d, who fetched the event, announced it", w.from)
		}
		if w.from != 0 {
			holders[w.from] = true
		}
		told[[2]int{w.from, w.to}]++
		if d := w.at.Sub(start); d > secondAgain+againSpread+announceGap {
			t.Fatalf("member %d still announces after %v", w.from, d)
		}
	}
	if len(holders) == 0 {
		t.Fatal("no holder announced")
	}
	for k, n := range told {
		if n > 2 {
			t.Fatalf("member %d announced to %d %d times", k[0], k[1], n)
		}
	}
}

// An author tells every member with a session, a holder only PassOn of them in a round.
func TestAHolderAnnouncesToAFewInARound(t *testing.T) {
	c := newCluster(t, 20, 20)
	c.live = func(a, b [32]byte) bool { return a != b }
	c.rosterOf(20, nil)
	c.catchUp(20)
	c.advance(activeFor + time.Minute)
	sent := c.watch()
	c.say(0, "to a few")
	c.advance(time.Minute)
	type round struct {
		from int
		at   time.Time
	}
	told := map[round]int{}
	for _, w := range *sent {
		if w.news != nil {
			told[round{w.from, w.at}]++
		}
	}
	author, holders := 0, 0
	for r, n := range told {
		if r.from == 0 {
			author = max(author, n)
			continue
		}
		holders++
		if n > PassOn {
			t.Fatalf("holder %d announced to %d members in a round", r.from, n)
		}
	}
	if author != 19 || holders == 0 {
		t.Fatalf("the author told %d of 19 in a round, %d rounds of holders", author, holders)
	}
}

// An event written after the first round of its conversation gets two rounds of its own.
func TestAnEventAfterTheFirstRoundHasRoundsOfItsOwn(t *testing.T) {
	c := newCluster(t, 5, 5)
	c.live = func(a, b [32]byte) bool { return a != b }
	c.rosterOf(5, nil)
	c.catchUp(5)
	c.advance(activeFor + time.Minute)
	c.say(0, "first")
	c.advance(firstAgain + againSpread + announceGap) // its first round is out
	raw, _, err := c.members[0].e.Log().AppendMessage(c.group, "second", 0, "", convlog.EventID{}, convlog.EventID{})
	if err != nil {
		t.Fatal(err)
	}
	second := c.members[0].e.Log().News(c.group, raw).GetIhave().GetEvent()
	sent := c.watch()
	if err := c.members[0].e.Publish(context.Background(), c.group, raw); err != nil {
		t.Fatal(err)
	}
	// the second round of the first event is out by now
	began := c.now
	c.advance(time.Minute)
	rounds := map[time.Time]bool{}
	for _, w := range *sent {
		if w.from == 0 && w.news != nil && bytes.Equal(w.news.GetEvent(), second) && w.at.Sub(began) > secondAgain-firstAgain {
			rounds[w.at] = true
		}
	}
	if len(rounds) != 2 {
		t.Fatalf("%d rounds of the second event after the first event's were over", len(rounds))
	}
}

// Letters that wait for a place when the engine stops are not dropped without a word.
func TestTheLettersDroppedAtStopAreCounted(t *testing.T) {
	c := newCluster(t, 2, 2)
	e := c.members[0].e
	e.cfg.Spawn = nil
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	for i := 0; i < asideSends+3; i++ {
		e.later(func() { <-stop })
	}
	j := journalOf(t)
	e.Stop()
	if got := j.String(); !strings.Contains(got, "letters that waited were dropped") || !strings.Contains(got, "count=3") {
		t.Fatalf("journal: %q", got)
	}
}
