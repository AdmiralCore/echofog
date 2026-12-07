package convsync

import (
	"bytes"
	"context"
	"crypto/rand"
	"sort"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

type timer struct {
	at time.Time
	f  func()
}

func (c *cluster) after(d time.Duration, f func()) {
	c.timers = append(c.timers, timer{c.now.Add(d), f})
}

// advance moves the clock by d, running what falls due on the way and delivering what it sends.
func (c *cluster) advance(d time.Duration) {
	c.t.Helper()
	end := c.now.Add(d)
	c.n.drain(c.t)
	for {
		sort.SliceStable(c.timers, func(i, j int) bool { return c.timers[i].at.Before(c.timers[j].at) })
		if len(c.timers) == 0 || c.timers[0].at.After(end) {
			break
		}
		next := c.timers[0]
		c.timers = c.timers[1:]
		if next.at.After(c.now) {
			c.now = next.at
		}
		next.f()
		c.n.drain(c.t)
	}
	c.now = end
}

// wire is what went over the network, as watched.
type wire struct {
	from, to int
	at       time.Time
	news     *convlog.IHave
	want     bool
	hello    bool
	event    []byte
}

// watch records what is sent from now on.
func (c *cluster) watch() *[]wire {
	index := map[[32]byte]int{}
	for i, m := range c.members {
		index[m.a.node] = i
	}
	var out []wire
	c.n.watch = func(from, to [32]byte, pm *chatpb.PersonalMessageProto) {
		w := wire{from: index[from], to: index[to], at: c.now, event: pm.GetConvEvent()}
		if raw := pm.GetConvSync(); len(raw) > 0 {
			if m, err := convlog.DecodeSync(raw); err == nil {
				w.news, w.want, w.hello = m.GetIhave(), m.GetWant() != nil, m.GetHello() != nil
			}
		}
		out = append(out, w)
	}
	return &out
}

// largeGroup is a group past MeshLimit whose members all hold the roster and sessions with each
// other.
func largeGroup(t *testing.T, size, outside int) *cluster {
	t.Helper()
	c := newCluster(t, size+outside, size)
	c.live = func(a, b [32]byte) bool { return a != b }
	c.rosterOf(size, nil)
	c.catchUp(size)
	c.advance(activeFor + time.Minute) // the group is quiet again: nothing is checked or repeated
	return c
}

func (c *cluster) holding(k int, text string) int {
	n := 0
	for i := 0; i < k; i++ {
		if c.texts(i)[text] {
			n++
		}
	}
	return n
}

// In a large group the event goes to a few in full; the others hear that it exists and ask for it,
// so all of them have it within two seconds.
func TestALargeGroupHearsOfAnEventAtOnce(t *testing.T) {
	c := largeGroup(t, 60, 0)
	c.say(0, "to all of you")
	c.advance(2 * time.Second)
	if got := c.holding(60, "to all of you"); got != 60 {
		t.Fatalf("after two seconds %d of 60 have the event", got)
	}
}

// A group up to MeshLimit gets the event in full: nothing is announced.
func TestASmallGroupAnnouncesNothing(t *testing.T) {
	c := newCluster(t, 12, 12)
	c.live = func(a, b [32]byte) bool { return a != b }
	c.rosterOf(12, nil)
	sent := c.watch()
	c.say(0, "small")
	c.advance(2 * time.Second)
	for _, w := range *sent {
		if w.news != nil {
			t.Fatalf("member %d announced to %d", w.from, w.to)
		}
	}
}

// Only the author, and a member who took the event in full from the author, announce it, to those
// they did not send it; nobody forwards an announcement or announces what it fetched.
func TestOnlyTheAuthorAndItsFirstReceiversAnnounce(t *testing.T) {
	c := largeGroup(t, 60, 0)
	sent := c.watch()
	c.say(0, "who announces")
	c.advance(3 * time.Second)
	first, full := map[int]bool{}, map[[2]int]bool{}
	for _, w := range *sent {
		if len(w.event) > 0 {
			full[[2]int{w.from, w.to}] = true
			if w.from == 0 {
				first[w.to] = true
			}
		}
	}
	if len(first) != MaxFanout {
		t.Fatalf("the author sent %d members the event", len(first))
	}
	byAuthor := map[int]bool{}
	announcers := map[int]bool{}
	for _, w := range *sent {
		if w.news == nil {
			continue
		}
		announcers[w.from] = true
		if w.from != 0 && !first[w.from] {
			t.Fatalf("member %d announced: it is neither the author nor a first receiver", w.from)
		}
		if w.to == 0 || full[[2]int{w.from, w.to}] {
			t.Fatalf("member %d announced to %d, who has it from them or wrote it", w.from, w.to)
		}
		if w.from == 0 {
			byAuthor[w.to] = true
		}
		if len(w.news.Event) != 32 || len(w.news.Heads) == 0 || len(w.news.Heads) > maxHeads {
			t.Fatalf("announcement %x with %d heads", w.news.Event, len(w.news.Heads))
		}
	}
	if len(byAuthor) != AnnounceFanout || len(announcers) < 2 { // a sample of the 59-MaxFanout who were not sent it
		t.Fatalf("the author announced to %d members, %d announced", len(byAuthor), len(announcers))
	}
}

// Announcements go to those with a session up only.
func TestOnlyOnlineMembersAreAnnouncedTo(t *testing.T) {
	c := largeGroup(t, 60, 0)
	c.live = func(a, b [32]byte) bool {
		for i := 20; i < 60; i++ {
			if c.members[i].a.node == b {
				return false
			}
		}
		return a != b
	}
	sent := c.watch()
	c.say(0, "who is here")
	c.advance(2 * time.Second)
	n := 0
	for _, w := range *sent {
		if w.news != nil {
			n++
			if w.to >= 20 {
				t.Fatalf("announced to %d, who is not online", w.to)
			}
		}
	}
	if n == 0 {
		t.Fatal("nothing was announced")
	}
}

// At most one announcement a second goes to one member of one conversation, the newest.
func TestAnnouncementsToOneMemberAreOneASecond(t *testing.T) {
	c := largeGroup(t, 60, 0)
	sent := c.watch()
	c.say(0, "one")
	c.say(0, "two")
	c.say(0, "three")
	c.advance(3 * time.Second)
	// who is told is a random sample, so a member may still lack an event here: the announcements again and the
	// checks bring it. Moved on the test clock, within the time the group stays active.
	texts := []string{"one", "two", "three"}
	for i := 0; i < 60 && c.holding(60, texts[0])+c.holding(60, texts[1])+c.holding(60, texts[2]) < 3*60; i++ {
		c.advance(5 * time.Second)
	}
	last := map[[2]int]time.Time{}
	for _, w := range *sent {
		if w.news == nil {
			continue
		}
		k := [2]int{w.from, w.to}
		if prev, ok := last[k]; ok && w.at.Sub(prev) < time.Second {
			t.Fatalf("%d announced to %d twice within %v", w.from, w.to, w.at.Sub(prev))
		}
		last[k] = w.at
	}
	for _, text := range texts {
		if got := c.holding(60, text); got != 60 {
			t.Fatalf("%d of 60 have %q", got, text)
		}
	}
}

// A message that was written long ago is not announced.
func TestAnOldEventIsNotAnnounced(t *testing.T) {
	c := largeGroup(t, 60, 0)
	raw, _, err := c.members[0].e.Log().AppendMessage(c.group, "old", 0, "", convlog.EventID{}, convlog.EventID{})
	if err != nil {
		t.Fatal(err)
	}
	c.advance(10 * time.Minute)
	sent := c.watch()
	_ = c.members[0].e.Publish(context.Background(), c.group, raw)
	c.advance(2 * time.Second)
	for _, w := range *sent {
		if w.news != nil {
			t.Fatalf("an old event was announced by %d", w.from)
		}
	}
}

func hash32(t *testing.T) []byte {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

// tell hands member to an announcement as member from sends it.
func (c *cluster) tell(from, to int, m *convlog.IHave) {
	c.t.Helper()
	raw, err := convlog.EncodeSync(&convlog.Sync{M: &convlog.Sync_Ihave{Ihave: m}})
	if err != nil {
		c.t.Fatal(err)
	}
	c.members[to].e.Receive(context.Background(), c.members[from].a.node, &chatpb.PersonalMessageProto{ConvSync: raw})
}

func wants(sent []wire, from int) int {
	n := 0
	for _, w := range sent {
		if w.want && w.from == from {
			n++
		}
	}
	return n
}

// A malformed or empty announcement, and one from somebody outside the group, asks for nothing.
func TestAMalformedAnnouncementIsRefused(t *testing.T) {
	c := largeGroup(t, 60, 1)
	id := c.group.ID[:]
	nine := make([][]byte, 9)
	for i := range nine {
		nine[i] = hash32(t)
	}
	sent := c.watch()
	for from, m := range []*convlog.IHave{
		1: {Conv: id},
		2: {Event: hash32(t)},
		3: {Conv: id, Event: hash32(t)[:31]},
		4: {Conv: id, Event: hash32(t), Heads: nine},
		5: {Conv: id, Event: hash32(t), Heads: [][]byte{hash32(t)[:16]}},
		6: {Conv: id, Heads: [][]byte{hash32(t)}},
	} {
		if m != nil {
			c.tell(from, 30, m)
		}
	}
	c.tell(60, 30, &convlog.IHave{Conv: id, Event: hash32(t)})
	c.advance(5 * time.Second)
	if n := wants(*sent, 30); n != 0 {
		t.Fatalf("%d wants after malformed announcements", n)
	}
	c.tell(7, 30, &convlog.IHave{Conv: id, Event: hash32(t)})
	c.advance(5 * time.Second)
	if n := wants(*sent, 30); n != 1 {
		t.Fatalf("a good announcement led to %d wants", n)
	}
}

// A node asks only for what it lacks, after AnnounceWait, and not for what arrived meanwhile.
func TestAWantWaitsForTheEventOnItsWay(t *testing.T) {
	c := largeGroup(t, 60, 0)
	raw, _, err := c.members[1].e.Log().AppendMessage(c.group, "on its way", 0, "", convlog.EventID{}, convlog.EventID{})
	if err != nil {
		t.Fatal(err)
	}
	msg := c.members[1].e.Log().News(c.group, raw)
	sent := c.watch()
	c.tell(1, 30, msg.GetIhave())
	c.advance(299 * time.Millisecond) // just under AnnounceWait
	if n := wants(*sent, 30); n != 0 {
		t.Fatalf("asked at once: %d", n)
	}
	c.members[30].e.Receive(context.Background(), c.members[1].a.node, &chatpb.PersonalMessageProto{ConvEvent: raw})
	c.advance(time.Second)
	if n := wants(*sent, 30); n != 0 {
		t.Fatalf("asked for what had arrived: %d", n)
	}
	c.tell(1, 30, msg.GetIhave())
	c.advance(time.Second)
	if n := wants(*sent, 30); n != 0 {
		t.Fatalf("asked for what is held: %d", n)
	}
}

// A flood of announcements asks at most once a second, and one member is heard five times at once
// and then once a second.
func TestAnnouncementsAreBoundedOnTheWayIn(t *testing.T) {
	c := largeGroup(t, 60, 0)
	id := c.group.ID[:]
	sent := c.watch()
	for from := 1; from <= 20; from++ {
		c.tell(from, 30, &convlog.IHave{Conv: id, Event: hash32(t)})
	}
	c.advance(900 * time.Millisecond)
	if n := wants(*sent, 30); n != 1 {
		t.Fatalf("%d wants for twenty announcements at once", n)
	}
	c.advance(10 * time.Second)
	held := c.members[40].e.Log().News(c.group, c.roster).GetIhave()
	before := wants(*sent, 30)
	for i := 0; i < 5; i++ {
		c.tell(41, 30, held)
	}
	c.tell(41, 30, &convlog.IHave{Conv: id, Event: hash32(t)}) // the sixth of that instant
	c.advance(5 * time.Second)
	if n := wants(*sent, 30) - before; n != 0 {
		t.Fatalf("the sixth announcement of an instant was heard: %d wants", n)
	}
}

// While a group is active the node compares it with one online member at a time, twice a minute,
// with a window or without: what both pushes and announcements missed comes within half a minute.
// A stopped engine checks nothing.
func TestAnActiveGroupIsCheckedWithoutAWindow(t *testing.T) {
	c := newCluster(t, 10, 10)
	c.rosterOf(10, nil)
	miss := c.members[3].a.node
	c.n.cut = func(_, to [32]byte) bool { return bytes.Equal(to[:], miss[:]) }
	c.say(0, "missed")
	c.advance(time.Second)
	c.n.cut = nil
	// sessions from now on: nothing was announced again before, so only the check can bring it
	c.advance(10 * time.Second)
	c.live = func(a, b [32]byte) bool { return a != b }
	sent := c.watch()
	hellos := func() (at []time.Time) {
		for _, w := range *sent {
			if w.hello && w.from == 3 {
				at = append(at, w.at)
			}
		}
		return
	}
	c.members[3].e.markActive(c.group) // an event of the group was just heard of
	c.advance(36 * time.Second)
	if !c.texts(3)["missed"] {
		t.Fatal("the missed message did not come")
	}
	c.advance(3 * time.Minute)
	at := hellos()
	if len(at) < 5 || len(at) > 9 {
		t.Fatalf("%d checks in about three and a half minutes", len(at))
	}
	for i := 1; i < len(at); i++ {
		if d := at[i].Sub(at[i-1]); d < checkEvery-checkJitter || d > checkEvery+checkJitter+checkTick {
			t.Fatalf("two checks %v apart", d)
		}
	}
	// ten quiet minutes: the group is not active any more
	c.advance(10 * time.Minute)
	n := len(hellos())
	c.advance(2 * time.Minute)
	if len(hellos()) != n {
		t.Fatalf("a quiet group was checked %d times", len(hellos())-n)
	}
	c.members[3].e.markActive(c.group)
	c.members[3].e.Stop()
	n = len(hellos())
	c.advance(2 * time.Minute)
	if len(hellos()) != n {
		t.Fatal("checked after the engine was stopped")
	}
}
