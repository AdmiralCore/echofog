package app_test

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// The window of the other device learns that a chat's silence or rule changed under it.
func TestTheOtherDeviceTellsItsWindowAboutSilenceAndRules(t *testing.T) {
	p := newOwnPair(t)
	p.fromB(t, "тише")
	ref := dm(p.b.nodeHex())
	var told []app.ConvChange
	cancel := p.a2.app.SubscribeChats(func(c app.ConvChange) {
		if c.Prefs {
			told = append(told, c)
		}
	})
	defer cancel()
	if err := p.a.app.ChatMuteUntil(ref, testNow.Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if len(told) != 1 || told[0].Ref != ref {
		t.Fatalf("after the silence: %+v", told)
	}
	if err := p.a.app.SetChatNotify(ref, app.NotifyNone); err != nil {
		t.Fatal(err)
	}
	if len(told) != 2 || told[1].Ref != ref {
		t.Fatalf("after the rule: %d changes", len(told))
	}
}
