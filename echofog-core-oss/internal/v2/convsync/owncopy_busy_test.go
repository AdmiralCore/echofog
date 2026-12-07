package convsync

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// A device that was away is handed many copies at once. What is over the rate of one instant is not thrown away: it is
// refused for now, so that it is not acknowledged and comes again.
func TestCopiesOverTheRateComeAgainAndAllArrive(t *testing.T) {
	c := newCluster(t, 2, 0)
	a, b := c.members[0], c.members[1]
	box := &ownBox{}
	a.e.cfg.Own = box
	a2 := secondDevice(t, c, a)
	dm := a.e.DM(b.a.pub)
	const letters = 1000
	var ids []convlog.EventID
	for range letters {
		raw, id, err := a.e.Log().AppendMessage(dm, "while away", 0, "", convlog.EventID{}, convlog.EventID{})
		if err != nil {
			t.Fatal(err)
		}
		if err := a.e.Publish(context.Background(), dm, raw); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	waiting := append([]*chatpb.PersonalMessageProto(nil), box.got...)
	if len(waiting) != letters {
		t.Fatalf("%d copies", len(waiting))
	}
	rounds := 0
	for ; len(waiting) > 0 && rounds < 20; rounds++ {
		var left []*chatpb.PersonalMessageProto
		for _, cp := range waiting {
			taken, err := a2.TakeOwn(context.Background(), cp)
			switch {
			case !taken || err != nil && !errors.Is(err, ErrBusy):
				t.Fatalf("TakeOwn: %v %v", taken, err)
			case err != nil:
				left = append(left, cp)
			}
		}
		waiting = left
		c.now = c.now.Add(time.Minute) // the letters nobody took are offered again once a minute
	}
	if rounds < 2 {
		t.Fatal("the rate was not applied")
	}
	for i, id := range ids {
		if _, ok := a2.Log().Message(a2.DM(b.a.pub), id); !ok {
			t.Fatalf("letter %d of %d never arrived (%d rounds)", i, letters, rounds)
		}
	}
}
