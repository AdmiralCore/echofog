package app_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/node"
)

func TestAMemberThatHidesItsPresenceIsNotShownOnline(t *testing.T) {
	_, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	alice.befriend(t, bob)
	alice.rig.rt.status = node.Status{Sessions: []node.SessionStatus{{Node: node.NodeID(bob.node), Device: node.DeviceID(bob.node)}}}
	row := func() app.GroupMember {
		t.Helper()
		ms, err := alice.app.GroupMembers(id)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range ms {
			if m.Node == bob.nodeHex() {
				return m
			}
		}
		t.Fatalf("no bob among %+v", ms)
		return app.GroupMember{}
	}
	if m := row(); !m.Online || m.HidesPresence {
		t.Fatalf("before: %+v", m)
	}
	alice.app.OnIncoming(context.Background(), bob.node, &chatpb.PersonalMessageProto{Profile: &chatpb.Profile{Version: 5, HidesPresence: true}})
	if m := row(); m.Online || !m.HidesPresence {
		t.Fatalf("hidden: %+v", m)
	}
}

func TestTheSettingReachesTheContactsAfterAQuitWithinThePause(t *testing.T) {
	net, a, _ := mutual(t)
	if err := a.app.SetHidePresence(true); err != nil {
		t.Fatal(err)
	}
	// the app is closed before the pause is over; the next one has its own timers
	start := func() *timerBox {
		t.Helper()
		cfg, timers := a.cfg, &timerBox{}
		cfg.ReadAfter = timers.after
		again, err := app.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		again.WatchLinks()
		return timers
	}
	start().fire()
	if got := net.profiles(a.node); len(got) != 1 || !got[0].GetHidesPresence() {
		t.Fatalf("after the restart: %v", got)
	}
	if n := start().fire(); n != 0 {
		t.Fatalf("told once more: %d timers", n)
	}
}

// midSend is a chat port that runs mid once, in the middle of the first letter.
type midSend struct {
	*chatPort
	mid *func()
}

func (p midSend) Send(ctx context.Context, to [32]byte, m *chatpb.PersonalMessageProto) ([16]byte, error) {
	if f := *p.mid; f != nil {
		*p.mid = nil
		f()
	}
	return p.chatPort.Send(ctx, to, m)
}

func TestTheSettingSwitchedWhileItIsBeingToldIsStillDue(t *testing.T) {
	net, a, _ := mutual(t)
	var mid func()
	start := func() (*app.App, *timerBox) {
		t.Helper()
		cfg, timers := a.cfg, &timerBox{}
		cfg.ReadAfter, cfg.Chat = timers.after, midSend{cfg.Chat.(*chatPort), &mid}
		again, err := app.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return again, timers
	}
	first, timers := start()
	if err := first.SetHidePresence(true); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	mid = func() {
		go func() { done <- first.SetHidePresence(false) }()
		select { // it gets as far as it can while the letters are going out
		case err := <-done:
			done <- err
		case <-time.After(200 * time.Millisecond):
		}
	}
	timers.fire()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// closed before the next pause is over
	again, after := start()
	again.WatchLinks()
	after.fire()
	if got := net.profiles(a.node); len(got) == 0 || got[len(got)-1].GetHidesPresence() {
		t.Fatalf("the last the contact is told: %v", got)
	}
}
