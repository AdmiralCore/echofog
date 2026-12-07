package convsync

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// A change of the members that comes from its own author is answered with a comparison - but not the
// change by which that author leaves: who left is told nothing of the group any more.
func TestTheOneWhoLeftIsNotToldTheDigest(t *testing.T) {
	c := newCluster(t, 4, 4)
	c.rosterOf(4, nil)
	b, gone := c.members[1], c.members[3]
	c.live = func(self, _ [32]byte) bool { return self == b.a.node }
	body, err := proto.Marshal(&convlog.MemberBody{Action: convlog.MemberRemove, Member: gone.a.pub[:]})
	if err != nil {
		t.Fatal(err)
	}
	raw, _, err := gone.e.Log().Append(c.group, convlog.Draft{Kind: convlog.KindMember, Body: body})
	if err != nil {
		t.Fatal(err)
	}
	var told int
	c.n.watch = func(from, to [32]byte, _ *chatpb.PersonalMessageProto) {
		if from == b.a.node && to == gone.a.node {
			told++
		}
	}
	b.e.Receive(context.Background(), gone.a.node, &chatpb.PersonalMessageProto{ConvEvent: raw})
	c.n.drain(t)
	if b.e.Log().Participant(c.group, gone.a.id) {
		t.Fatal("the stand is wrong: the leaving did not count")
	}
	if told != 0 {
		t.Fatalf("%d messages went to the one who left", told)
	}
}
