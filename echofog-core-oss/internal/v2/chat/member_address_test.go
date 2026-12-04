package chat

import (
	"testing"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// A contact that asks for our address in a letter to a member is answered with the introduction.
func TestAnAddressRequestInAMemberLetterIsAnswered(t *testing.T) {
	e := newKenv(t)
	var a *peer
	var own *chatpb.Intro
	base := e.w.tune
	e.w.tune = func(sc *ServiceConfig) {
		base(sc)
		self := sc.Self.Node
		sc.IsContact = func([32]byte) bool { return true }
		sc.Intro = func() *chatpb.Intro {
			if a == nil || self != a.self.Node {
				return nil
			}
			return own
		}
	}
	a = e.w.newPeer()
	b := e.w.newPeer()
	own = introOf(t, a, 1)
	if err := a.svc.SetMembers(MemberSelf{}, &memberSink{member: true}); err != nil {
		t.Fatal(err)
	}
	a.svc.members.Load().inbox.Control(b.self.Node, &chatpb.Control{Kind: &chatpb.Control_AddressRequest{
		AddressRequest: &chatpb.AddressRequest{Nonce: make([]byte, chatpb.AddressNonceLen)}}})
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	for _, it := range a.svc.items {
		if it.To == b.self.Node && it.Carry {
			return
		}
	}
	t.Error("no letter with the introduction goes to the one who asked")
}
