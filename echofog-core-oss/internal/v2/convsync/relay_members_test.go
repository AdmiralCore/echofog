package convsync

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// roleEvent is a membership event of the owner, written but not sent.
func (c *cluster) roleEvent(i int) []byte {
	c.t.Helper()
	role := "subscriber"
	if i%2 == 0 {
		role = "member"
	}
	body, err := proto.Marshal(&convlog.MemberBody{Action: convlog.MemberRole, Member: c.members[len(c.members)-1].a.pub[:], Role: role})
	if err != nil {
		c.t.Fatal(err)
	}
	raw, _, err := c.members[0].e.Log().Append(c.group, convlog.Draft{Kind: convlog.KindMember, Body: body})
	if err != nil {
		c.t.Fatal(err)
	}
	return raw
}

// roleChange is such an event sent by its author.
func (c *cluster) roleChange(i int) {
	c.t.Helper()
	if err := c.members[0].e.Publish(context.Background(), c.group, c.roleEvent(i)); err != nil {
		c.t.Fatal(err)
	}
	c.n.drain(c.t)
}

// Who joins a small space knows nobody in it yet but the one who let it in: the join reaches that
// one only. So a change of the members that comes from its own author is carried to every member
// one holds a session with, not to a few: otherwise most members never learn of it.
func TestSmallGroupCarriesAChangeOfMembersToEverybody(t *testing.T) {
	c := newCluster(t, 8, 8)
	c.rosterOf(8, nil)
	a, b := c.members[0], c.members[1]
	c.n.cut = func(from, to [32]byte) bool { return from == a.a.node && to != b.a.node }
	c.live = func(self, _ [32]byte) bool { return self == b.a.node }

	before := c.n.sentBy[b.a.node]
	c.roleChange(0)
	if got := c.n.sentBy[b.a.node] - before; got != 7 {
		t.Fatalf("b sent %d messages: want the change to all 6 others and one comparison with its author", got)
	}
}

// Who gets a change from somebody else than its author carries it to a few, as any news: otherwise
// every change would be copied by everybody to everybody.
func TestSmallGroupCarriesAChangeFromAThirdMemberToAFew(t *testing.T) {
	c := newCluster(t, 8, 8)
	c.rosterOf(8, nil)
	b, d := c.members[1], c.members[2]
	c.live = func(self, _ [32]byte) bool { return self == d.a.node }
	raw := c.roleEvent(0)
	before := c.n.sentBy[d.a.node]
	d.e.Receive(context.Background(), b.a.node, &chatpb.PersonalMessageProto{ConvEvent: raw})
	c.n.drain(t)
	if got := c.n.sentBy[d.a.node] - before; got == 0 || got > PassOn {
		t.Fatalf("a change that came from a third member went on to %d, want 1..%d", got, PassOn)
	}
}

// The wide carrying is for the changes a space really has: one author cannot make a member send
// every one of a stream of them to everybody.
func TestSmallGroupCarriesOnlySoManyChangesWide(t *testing.T) {
	c := newCluster(t, 8, 8)
	c.rosterOf(8, nil)
	a, b := c.members[0], c.members[1]
	c.n.cut = func(from, to [32]byte) bool { return from == a.a.node && to != b.a.node }
	c.live = func(self, _ [32]byte) bool { return self == b.a.node }

	before := c.n.sentBy[b.a.node]
	const changes = wideBurst + 10
	for i := 0; i < changes; i++ {
		c.roleChange(i)
	}
	if got, most := c.n.sentBy[b.a.node]-before, wideBurst*(6+1)+10*PassOn; got > most {
		t.Fatalf("%d changes in an instant made b send %d messages, more than %d", changes, got, most)
	}
}

// The author of a change of the members may lack what happened while it was not one yet: who gets
// the change from it compares logs with it. Here the author lacks a message the receiver holds.
func TestSmallGroupComparesLogsWithTheAuthorOfAChange(t *testing.T) {
	c := newCluster(t, 4, 4)
	c.rosterOf(4, nil)
	a, d := c.members[0], c.members[2]
	c.n.cut = func(from, to [32]byte) bool { return from == d.a.node && to == a.a.node }
	c.say(2, "пока автор не видел")
	c.n.drain(t)
	if c.texts(0)["пока автор не видел"] || !c.texts(1)["пока автор не видел"] {
		t.Fatal("the stand is wrong")
	}
	c.roleChange(1)
	if !c.texts(0)["пока автор не видел"] {
		t.Fatal("nobody compared logs with the author of the change: it still lacks what it missed")
	}
}
