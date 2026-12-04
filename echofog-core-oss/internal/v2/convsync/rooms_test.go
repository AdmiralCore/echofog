package convsync

import (
	"context"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

type roomEar struct {
	*Engine
	got *[]string
}

func (r roomEar) TakeMember(ctx context.Context, pub [32]byte, m *chatpb.PersonalMessageProto) error {
	r.Heard(ctx, pub)
	*r.got = append(*r.got, m.GetMetadata())
	return nil
}

func TestAnAnnouncementOfARoomGoesToTheQueueOfTheMember(t *testing.T) {
	w := newMailWorld(t, 2)
	var got []string
	w.ms[1].inbox.Handler = roomEar{w.ms[1].eng, &got}
	md := `fogcall2:{"v":1,"k":"enter","g":"g1","r":"room"}`
	if !w.ms[0].eng.SendRoom(w.group, NodeOf(w.ms[1].pub), &chatpb.PersonalMessageProto{Metadata: md}, nil) {
		t.Fatal("no queue of the member")
	}
	w.deliver()
	if len(got) != 1 || got[0] != md {
		t.Fatalf("the member got %q", got)
	}
	to := NodeOf(w.ms[1].pub)
	if live, seen, ok := w.ms[0].eng.Presence(w.group, to); live || seen || !ok {
		t.Fatalf("a member not heard of: live %v, seen %v, %v", live, seen, ok)
	}
	var mine []string
	w.ms[0].inbox.Handler = roomEar{w.ms[0].eng, &mine}
	w.ms[1].eng.SendRoom(w.group, NodeOf(w.ms[0].pub), &chatpb.PersonalMessageProto{Metadata: md}, nil)
	w.deliver()
	if _, seen, _ := w.ms[0].eng.Presence(w.group, to); !seen {
		t.Fatal("a member whose letter came is not seen")
	}
	w.pass(SeenFor + time.Minute)
	if _, seen, _ := w.ms[0].eng.Presence(w.group, to); seen {
		t.Fatal("seen for ever")
	}
	w.live = true
	if live, seen, _ := w.ms[0].eng.Presence(w.group, to); !live || !seen {
		t.Fatal("a session is not seen")
	}
	if w.ms[0].eng.SendRoom(w.group, [32]byte{1}, &chatpb.PersonalMessageProto{Metadata: md}, nil) {
		t.Fatal("a queue for a stranger")
	}
}
