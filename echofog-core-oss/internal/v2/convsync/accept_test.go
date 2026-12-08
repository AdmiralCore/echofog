package convsync

import (
	"bytes"
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// What the user sees of a conversation, and how often it was told of a change.
type seen struct {
	digest        []byte
	unread, heard int
}

func watch(l *convlog.Log, c convlog.Conv) func() seen {
	heard := 0
	l.OnChange(func(convlog.Change) { heard++ })
	return func() seen {
		m, _ := l.Meta(c)
		return seen{l.Digest(c), m.Unread, heard}
	}
}

func (s seen) same(o seen) bool {
	return bytes.Equal(s.digest, o.digest) && s.unread == o.unread && s.heard == o.heard
}

// A second source of an event changes nothing, whichever of the two came first.
func TestASecondSourceOfAnEventChangesNothing(t *testing.T) {
	ctx := context.Background()
	for _, distributorFirst := range []bool{false, true} {
		w := newMailWorld(t, 4)
		w.deliver()
		from := NodeOf(w.ms[0].pub)
		raw := said(t, w.ms[0].eng, w.group, "once")
		tape := taped(w, 1, false, 2, 3)
		e := w.ms[1].eng
		look := watch(e.Log(), w.group)
		start := look()
		member, distributor := Origin{Peer: &from}, Origin{}
		first, second := member, distributor
		if distributorFirst {
			first, second = distributor, member
		}
		if fresh, err := e.Accept(ctx, first, w.group, raw); err != nil || !fresh {
			t.Fatalf("distributor first %v: fresh %v, %v", distributorFirst, fresh, err)
		}
		after := look()
		if after.same(start) || after.unread != start.unread+1 {
			t.Fatalf("distributor first %v: not taken as news: %+v", distributorFirst, after)
		}
		// a member's event is passed on, a distributor's is not
		if went, _ := tape.take(); (len(went) == 0) != distributorFirst {
			t.Errorf("distributor first %v: went %v", distributorFirst, went)
		}
		if fresh, err := e.Accept(ctx, second, w.group, raw); err != nil || fresh {
			t.Errorf("distributor first %v, the second: fresh %v, %v", distributorFirst, fresh, err)
		}
		if now := look(); !now.same(after) {
			t.Errorf("distributor first %v: the second changed %+v to %+v", distributorFirst, after, now)
		}
		if went, _ := tape.take(); len(went) != 0 {
			t.Errorf("distributor first %v: the second sent %v", distributorFirst, went)
		}
	}
}

func TestACatchUpFromADistributorIsTakenAsHistory(t *testing.T) {
	w := newMailWorld(t, 2)
	w.deliver()
	raw := said(t, w.ms[0].eng, w.group, "while away")
	tape := taped(w, 1, false, 0)
	e := w.ms[1].eng
	if fresh, err := e.Accept(context.Background(), Origin{History: true}, w.group, raw); err != nil || !fresh {
		t.Fatalf("fresh %v, %v", fresh, err)
	}
	if went, _ := tape.take(); len(went) != 0 {
		t.Errorf("went %v", went)
	}
}
