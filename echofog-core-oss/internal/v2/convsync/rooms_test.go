package convsync

import (
	"context"
	"testing"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

type roomEar struct {
	*Engine
	got *[]string
}

func (r roomEar) TakeMember(_ context.Context, _ [32]byte, m *chatpb.PersonalMessageProto) error {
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
	if w.ms[0].eng.SendRoom(w.group, [32]byte{1}, &chatpb.PersonalMessageProto{Metadata: md}, nil) {
		t.Fatal("a queue for a stranger")
	}
}
