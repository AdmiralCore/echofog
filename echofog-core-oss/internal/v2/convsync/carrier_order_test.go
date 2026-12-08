package convsync

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// Which way an event of a space and what is said about it go to whom: the table the sending is held
// to while it is taken apart. "short" is the session (SendSpace), "plain" is chat/2 (Send), "letter"
// the queue of a member; then the member and what went: an event or a sync message.

type wayTape struct {
	mu    sync.Mutex
	index map[[32]byte]int
	log   []string
	kept  []*chatpb.PersonalMessageProto
}

func (t *wayTape) add(way string, to [32]byte, m *chatpb.PersonalMessageProto) {
	t.mu.Lock()
	defer t.mu.Unlock()
	what := "sync"
	if len(m.GetConvEvent()) > 0 {
		what = "event"
	}
	t.log = append(t.log, fmt.Sprintf("%s %d %s", way, t.index[to], what))
	t.kept = append(t.kept, m)
}

func (t *wayTape) Send(_ context.Context, to [32]byte, m *chatpb.PersonalMessageProto) error {
	t.add("plain", to, m)
	return nil
}

func (t *wayTape) SendSpace(_ context.Context, to [32]byte, m *chatpb.PersonalMessageProto) error {
	t.add("short", to, m)
	return nil
}

func (t *wayTape) SendMember(_ context.Context, to chat.MemberAddress, m *chatpb.PersonalMessageProto) error {
	t.add("letter", to.Node, m)
	return nil
}

// take returns what was recorded since the last take.
func (t *wayTape) take() (log []string, kept []*chatpb.PersonalMessageProto) {
	t.mu.Lock()
	defer t.mu.Unlock()
	log, kept, t.log, t.kept = t.log, t.kept, nil, nil
	return log, kept
}

func (t *wayTape) check(tb testing.TB, step string, want ...string) {
	tb.Helper()
	got, _ := t.take()
	if !slices.Equal(got, want) {
		tb.Fatalf("%s: went [%s], want [%s]", step, strings.Join(got, ", "), strings.Join(want, ", "))
	}
}

// taped records the ways of member i, who holds a session with the members named.
func taped(w *mailWorld, i int, letters bool, sessions ...int) *wayTape {
	t := &wayTape{index: map[[32]byte]int{}}
	for j, m := range w.ms {
		t.index[NodeOf(m.pub)] = j
	}
	w.sessions = map[[2]int]bool{}
	for _, j := range sessions {
		w.sessions[[2]int{i, j}] = true
	}
	e := w.ms[i].eng
	e.cfg.Net, e.cfg.Letters = t, nil
	if letters {
		e.cfg.Letters = t
	}
	return t
}

func said(t *testing.T, e *Engine, g convlog.Conv, text string) []byte {
	t.Helper()
	raw, _, err := e.Log().AppendMessage(g, text, 0, "", convlog.EventID{}, convlog.EventID{})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestTheWaysOfAPublishedEvent(t *testing.T) {
	for _, tc := range []struct {
		name     string
		letters  bool
		sessions []int
		want     []string
	}{
		{"with queues: those away by letter first, then those with a session", true, []int{2},
			[]string{"letter 1 event", "letter 3 event", "short 2 event"}},
		{"without queues: all by chat/2, a session making it short", false, []int{2},
			[]string{"plain 1 event", "short 2 event", "plain 3 event"}},
		{"nobody has a session", true, nil,
			[]string{"letter 1 event", "letter 2 event", "letter 3 event"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newMailWorld(t, 4)
			w.deliver()
			tape := taped(w, 0, tc.letters, tc.sessions...)
			e := w.ms[0].eng
			if err := e.Publish(context.Background(), w.group, said(t, e, w.group, "now")); err != nil {
				t.Fatal(err)
			}
			tape.check(t, tc.name, tc.want...)
		})
	}
}

// Above MeshLimit the event goes in full to MaxFanout members only; the others are told of it.
func TestTheWaysOfAnEventOfALargeGroup(t *testing.T) {
	for _, size := range []int{MeshLimit + 1, MeshLimit + 2} {
		c := newCluster(t, size, size)
		c.live = func(a, b [32]byte) bool { return a != b }
		c.rosterOf(size, nil)
		c.catchUp(size)
		tape := &wayTape{index: map[[32]byte]int{}}
		e := c.members[0].e
		e.cfg.Net = tape
		if err := e.Publish(context.Background(), c.group, said(t, e, c.group, "to many")); err != nil {
			t.Fatal(err)
		}
		got, _ := tape.take()
		events := 0
		for _, s := range got {
			if strings.HasSuffix(s, " event") {
				events++
			}
		}
		recipients := size - 1
		want := MaxFanout
		if recipients <= MeshLimit {
			want = recipients
		}
		if events != want {
			t.Errorf("%d members: %d got the event in full, want %d", size, events, want)
		}
		if recipients > MeshLimit && len(got) == events {
			t.Errorf("%d members: nobody else was told", size)
		}
	}
}

// What answers a comparison of a space goes over the session of the one who asked, into its queue
// while it has none, and by chat/2 when there are no queues.
func TestTheWaysOfAnAnswer(t *testing.T) {
	for _, tc := range []struct {
		name     string
		letters  bool
		sessions []int
		way      string
	}{
		{"a session", true, []int{1}, "short 1 "},
		{"no session", true, nil, "letter 1 "},
		{"no queues", false, nil, "plain 1 "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newMailWorld(t, 3)
			w.deliver()
			// member 1 asks what it lacks; its question is taken from its tape
			asker := taped(w, 1, false, 0)
			w.ms[1].eng.SyncSpace(w.group)
			_, asked := asker.take()
			if len(asked) == 0 {
				t.Fatal("nothing was asked")
			}
			tape := taped(w, 0, tc.letters, tc.sessions...)
			said(t, w.ms[0].eng, w.group, "missed")
			for _, q := range asked {
				if taken, err := w.ms[0].eng.Take(context.Background(), NodeOf(w.ms[1].pub), q); !taken || err != nil {
					t.Fatalf("taken %v, %v", taken, err)
				}
			}
			got, _ := tape.take()
			if len(got) == 0 {
				t.Fatal("no answer")
			}
			for _, s := range got {
				if !strings.HasPrefix(s, tc.way) {
					t.Errorf("an answer went %q, want %q", s, tc.way)
				}
			}
		})
	}
}

// An event taken is written once, whoever brings it again; a member with sessions passes it on to
// them, not back to the one it came from.
func TestWhatTakingAnEventSends(t *testing.T) {
	for _, tc := range []struct {
		name     string
		bringer  int // member 1 wrote it
		sessions []int
		want     []string
	}{
		{"without sessions nothing", 1, nil, nil},
		{"passed on to those with a session, not to the author", 1, []int{1, 2}, []string{"short 2 event"}},
		{"not back to the one who brought it", 2, []int{1, 2, 3}, []string{"short 3 event"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newMailWorld(t, 4)
			w.deliver()
			author, taker := w.ms[1].eng, w.ms[0].eng
			raw := said(t, author, w.group, "from one")
			tape := taped(w, 0, true, tc.sessions...)
			pm := &chatpb.PersonalMessageProto{ConvEvent: raw}
			if taken, err := taker.Take(context.Background(), NodeOf(w.ms[tc.bringer].pub), pm); !taken || err != nil {
				t.Fatalf("taken %v, %v", taken, err)
			}
			tape.check(t, "the first", tc.want...)
			held := bytes.Clone(taker.Log().Digest(w.group))
			// the same bytes again, from the author and from another member
			for _, from := range []int{1, 3} {
				if taken, err := taker.Take(context.Background(), NodeOf(w.ms[from].pub), pm); !taken || err != nil {
					t.Fatalf("again: taken %v, %v", taken, err)
				}
			}
			tape.check(t, "the repeat")
			if !bytes.Equal(held, taker.Log().Digest(w.group)) {
				t.Fatal("a repeat changed the log")
			}
		})
	}
}
