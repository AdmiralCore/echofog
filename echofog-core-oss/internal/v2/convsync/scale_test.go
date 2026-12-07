package convsync

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// GROUP-SYNC-SCALE-1: what one node sends for one event of a large space does not grow with the space.

// An event of a space of 200 is held by all within ten seconds, and nobody announces it to the whole space.
func TestAnEventReachesTwoHundredWithinTenSecondsAtABoundedCost(t *testing.T) {
	c := largeGroup(t, 200, 0)
	sent := c.watch()
	c.say(0, "to the crowd")
	c.advance(10 * time.Second)
	if got := c.holding(200, "to the crowd"); got != 200 {
		t.Fatalf("after ten seconds %d of 200 hold it", got)
	}
	news, events := map[int]int{}, map[int]int{}
	for _, w := range *sent {
		if w.news != nil {
			news[w.from]++
		}
		if len(w.event) > 0 {
			events[w.from]++
		}
	}
	// the author: at once and twice again, each time to AnnounceFanout
	if news[0] > 3*AnnounceFanout || events[0] > MaxFanout {
		t.Errorf("the author sent %d announcements and %d events", news[0], events[0])
	}
	total := 0
	for i := 0; i < 200; i++ {
		total += news[i] + events[i]
		// another: once as a first receiver, twice again to PassOn, and PassOn pushes
		if i > 0 && (news[i] > AnnounceFanout+2*PassOn || events[i] > PassOn) {
			t.Errorf("member %d sent %d announcements and %d events", i, news[i], events[i])
		}
	}
	if avg := total / 200; avg > 12 {
		t.Errorf("%d messages a member for one event", avg)
	}
}

// What a member of a large space passes on goes to members with a session, not to those away.
func TestAPassedOnEventOfALargeGroupGoesToMembersWithASession(t *testing.T) {
	c := newCluster(t, 200, 200)
	index := map[[32]byte]int{}
	for i, m := range c.members {
		index[m.a.node] = i
	}
	c.live = func(_, peer [32]byte) bool { return index[peer] < 60 }
	c.rosterOf(200, nil)
	c.catchUp(200)
	c.advance(time.Minute)
	sent := c.watch()
	c.say(0, "only to those here")
	c.advance(5 * time.Second)
	for _, w := range *sent {
		if len(w.event) > 0 && w.to >= 60 && w.from != 0 {
			t.Fatalf("member %d passed the event to %d, who has no session", w.from, w.to)
		}
	}
}

// The check of an active group asks less often the larger the group is: the request grows with the authors, so what a
// node sends for the checks does not.
func TestTheCheckOfALargeActiveGroupComesLessOften(t *testing.T) {
	asked := func(size int) (n int) {
		c := largeGroup(t, size, 0)
		sent := c.watch()
		c.say(0, "now it is active")
		c.advance(10*time.Minute - time.Second)
		for _, w := range *sent {
			if w.want && w.from == 7 {
				n++
			}
		}
		return n
	}
	if got := asked(60); got < 16 {
		t.Fatalf("a group of 60 was checked %d times in ten minutes", got)
	}
	if got := asked(200); got > 11 || got < 7 {
		t.Fatalf("a group of 200 was checked %d times in ten minutes", got)
	}
}

// The request of a comparison names every author: at 200 it is within 16 KB. It grows by about 58 bytes an author, so
// past some 900 authors it fits no message (chatpb.Buckets) — compressing it changes the wire.
func TestTheRequestOfAComparisonAtTwoHundredAuthorsIsWithinSixteenKilobytes(t *testing.T) {
	c := newCluster(t, 200, 200)
	c.rosterOf(200, nil)
	c.catchUp(200)
	log := c.members[0].e.Log()
	for i := 1; i < 200; i++ {
		raw, _, err := c.members[i].e.Log().AppendMessage(c.group, "x", 0, "", convlog.EventID{}, convlog.EventID{})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := log.Ingest(c.group, raw); err != nil {
			t.Fatal(err)
		}
	}
	b, err := convlog.EncodeSync(log.Want(c.group))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Want of 200 authors: %d bytes", len(b))
	if len(b) > 16<<10 {
		t.Fatalf("%d bytes", len(b))
	}
}
