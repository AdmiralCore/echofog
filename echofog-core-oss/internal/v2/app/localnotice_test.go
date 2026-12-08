package app_test

import (
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// 1087: service lines of a chat are of this device alone: kept apart from the conversation log, and after a restart.
func TestANewDeviceOfAContactLeavesALocalLine(t *testing.T) {
	r := newRig(t, app.ModePublic)
	if _, err := r.a.AddByLink(context.Background(), contactURL); err != nil {
		t.Fatal(err)
	}
	var kinds []app.NoticeKind
	stop := r.a.Subscribe(func(n app.Notice) { kinds = append(kinds, n.Kind) })
	defer stop()
	contact, stranger := nid(7), nid(33)
	r.a.Sink().Emit(node.Event{Kind: node.EventContactDevice, Contact: node.NodeID(stranger)})
	r.a.Sink().Emit(node.Event{Kind: node.EventContactDevice, Contact: node.NodeID(contact)})
	if got, err := r.a.LocalNotices(hexOf(stranger[:])); err != nil || len(got) != 0 {
		t.Fatalf("a stranger got a line: %v %v", got, err)
	}
	r.build(t, app.ModePublic) // a restart over the same store
	got, err := r.a.LocalNotices(hexOf(contact[:]))
	if err != nil || len(got) != 1 || got[0].Code != app.LocalNewDevice || got[0].At != testNow.UnixMilli() {
		t.Fatalf("lines %+v %v", got, err)
	}
	if len(kinds) != 1 || kinds[0] != app.NoticeLocalLine {
		t.Fatalf("the window was told %v", kinds)
	}
}

func TestLocalLinesAreBoundedAndGoWithTheContact(t *testing.T) {
	r := newRig(t, app.ModePublic)
	if _, err := r.a.AddByLink(context.Background(), contactURL); err != nil {
		t.Fatal(err)
	}
	peer := func() string { n := nid(7); return hexOf(n[:]) }()
	for i := 0; i < 60; i++ {
		code := app.LocalCodeVerified
		if i%2 == 0 {
			code = app.LocalSessionReset
		}
		if err := r.a.AddLocalNotice(peer, code); err != nil {
			t.Fatal(err)
		}
	}
	got, err := r.a.LocalNotices(peer)
	if err != nil || len(got) != 50 {
		t.Fatalf("%d lines: %v", len(got), err)
	}
	if err := r.a.AddLocalNotice(peer, "something"); err == nil {
		t.Fatal("an unknown code was kept")
	}
	if err := r.a.DeleteContact(peer); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.a.LocalNotices(peer); len(got) != 0 {
		t.Fatalf("%d lines stayed after the contact", len(got))
	}
}

// A blocked contact leaves no line: nothing of it is shown.
func TestABlockedContactLeavesNoLocalLine(t *testing.T) {
	r := newRig(t, app.ModePublic)
	if _, err := r.a.AddByLink(context.Background(), contactURL); err != nil {
		t.Fatal(err)
	}
	contact := nid(7)
	if err := r.a.Block(hexOf(contact[:])); err != nil {
		t.Fatal(err)
	}
	r.a.Sink().Emit(node.Event{Kind: node.EventContactDevice, Contact: node.NodeID(contact)})
	if got, err := r.a.LocalNotices(hexOf(contact[:])); err != nil || len(got) != 0 {
		t.Fatalf("a blocked contact got a line: %v %v", got, err)
	}
}

// 1087b: the session with a contact set up anew leaves one line, whichever side started it.
func TestASessionSetUpAnewLeavesOneLine(t *testing.T) {
	r := newRig(t, app.ModePublic)
	if _, err := r.a.AddByLink(context.Background(), contactURL); err != nil {
		t.Fatal(err)
	}
	contact, stranger := nid(7), nid(33)
	reset := &chatpb.Control{Kind: &chatpb.Control_Reset_{Reset_: &chatpb.Reset{}}}
	ev := r.a.ChatEvents(nil)
	if ev.Renewed == nil {
		t.Fatal("the app does not hear that a session was started anew")
	}
	ev.Control(stranger, reset)
	ev.Renewed(stranger)
	if got, _ := r.a.LocalNotices(hexOf(stranger[:])); len(got) != 0 {
		t.Fatalf("a stranger got a line: %v", got)
	}
	ev.Control(contact, reset)
	ev.Control(contact, reset) // the other side asks again and again
	ev.Renewed(contact)
	got, err := r.a.LocalNotices(hexOf(contact[:]))
	if err != nil || len(got) != 1 || got[0].Code != app.LocalSessionReset {
		t.Fatalf("lines %+v %v", got, err)
	}
}

func TestMarkingTheSafetyCodeLeavesALine(t *testing.T) {
	r := newRig(t, app.ModePublic)
	if _, err := r.a.AddByLink(context.Background(), contactURL); err != nil {
		t.Fatal(err)
	}
	n := nid(7)
	peer := hexOf(n[:])
	for _, on := range []bool{true, true, false} {
		if err := r.a.SetVerified(peer, on); err != nil {
			t.Fatal(err)
		}
	}
	got, err := r.a.LocalNotices(peer)
	if err != nil || len(got) != 1 || got[0].Code != app.LocalCodeVerified {
		t.Fatalf("lines %+v %v", got, err)
	}
}

func TestADeviceTurnedOffLeavesALineInEachChat(t *testing.T) {
	r := newRig(t, app.ModePublic)
	if _, err := r.a.AddByLink(context.Background(), contactURL); err != nil {
		t.Fatal(err)
	}
	if err := r.a.DeviceTurnedOff(); err != nil {
		t.Fatal(err)
	}
	n := nid(7)
	got, err := r.a.LocalNotices(hexOf(n[:]))
	if err != nil || len(got) != 1 || got[0].Code != app.LocalDeviceOff {
		t.Fatalf("lines %+v %v", got, err)
	}
}
