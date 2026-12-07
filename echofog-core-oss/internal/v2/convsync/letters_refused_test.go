package convsync

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"google.golang.org/protobuf/proto"
)

// byHash is m as a letter of member 0 to member 1 that names the sender's device list by hash.
func (w *mailWorld) byHash(m *chatpb.PersonalMessageProto) []byte {
	w.t.Helper()
	c := proto.Clone(m).(*chatpb.PersonalMessageProto)
	c.Id = "000102030405060708090a0b0c0d0e0f"
	content, err := objects.Marshal(c)
	if err != nil {
		w.t.Fatal(err)
	}
	seal, kem := w.ms[1].inbox.Keys.Public()
	env, err := chat.SealMember(w.ms[0].self, chat.MemberAddress{Node: NodeOf(w.ms[1].pub), SealKey: seal, KEM: kem}, content, w.clock())
	if err != nil {
		w.t.Fatal(err)
	}
	return env
}

// services.md 4.2.2: a letter past what is held for a missing list is acknowledged and dropped. Its event is not
// lost: the comparison of the space brings it.
func TestAnEventOfADroppedLetterComesByTheComparisonOfTheSpace(t *testing.T) {
	w := newMailWorld(t, 2)
	for i := range 8 { // every place the member has is taken
		env := w.byHash(&chatpb.PersonalMessageProto{ConvSync: []byte{byte(i + 1)}})
		if mine, ack := w.ms[1].inbox.Take(context.Background(), env); !mine || ack {
			t.Fatalf("letter %d: mine %v ack %v, want it left on the anchor", i, mine, ack)
		}
	}
	dropped := 0
	w.lose = func(to int, m *chatpb.PersonalMessageProto) bool {
		if to != 1 {
			return false
		}
		w.mu.Unlock() // the post holds the lock, and sealing and the inbox read the clock of the world
		env := w.byHash(m)
		_, ack := w.ms[1].inbox.Take(context.Background(), env)
		w.mu.Lock()
		if !ack {
			t.Error("a ninth letter was left on the anchor")
		}
		dropped++
		return true
	}
	w.publish(0, convlog.Draft{Kind: 200, Body: []byte("news")})
	w.deliver()
	if dropped == 0 || w.same(0, 1) {
		t.Fatalf("%d letters dropped, the logs are the same: %v", dropped, w.same(0, 1))
	}
	w.lose = nil // the request for the list makes the sender put it whole again, as the letters of this world do
	w.ms[0].eng.Start()
	w.ms[1].eng.Start()
	defer w.ms[0].eng.Stop()
	defer w.ms[1].eng.Stop()
	w.pass(7 * time.Hour)
	if !w.same(0, 1) {
		t.Error("the event did not come by the comparison")
	}
}
