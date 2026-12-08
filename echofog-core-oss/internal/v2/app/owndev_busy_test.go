package app_test

import (
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
)

// A copy over the rate of one instant is not taken: the letter is to come again, so chat/2 does not acknowledge it.
// The clock of the pair stands still, so nothing refills.
func TestACopyOverTheRateIsToComeAgain(t *testing.T) {
	p := newOwnPair(t)
	dm := p.a.eng.DM(p.b.pub)
	raw, _, err := p.a.eng.Log().AppendMessage(dm, "while away", 0, "", convlog.EventID{}, convlog.EventID{})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.a.eng.Publish(context.Background(), dm, raw); err != nil {
		t.Fatal(err)
	}
	p.w.mu.Lock()
	var cp *chatpb.PersonalMessageProto
	for _, m := range p.w.sent {
		if len(m.GetConvEvent()) > 0 {
			cp = m
		}
	}
	p.w.mu.Unlock()
	if cp == nil {
		t.Fatal("no copy")
	}
	take := func() error {
		return p.a2.app.ChatEvents(p.a2.st).Message(chat.Incoming{From: p.w.node, Device: p.w.dev, Message: cp})
	}
	for range convsync.EventBurst {
		if err = take(); err != nil {
			break
		}
	}
	if err = take(); err == nil {
		t.Fatal("a copy over the rate was acknowledged")
	}
}
