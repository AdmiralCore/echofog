package convsync

import (
	"bytes"
	"context"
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
