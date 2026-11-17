package app_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/binary"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// ---- MSG-AVA-1: the pose set of a member, on two runtimes ----------------------------------------------------------

func poseImage(w, h, size int) []byte {
	b := []byte("\x89PNG\r\n\x1a\n")
	b = binary.BigEndian.AppendUint32(b, 13)
	b = append(b, "IHDR"...)
	b = binary.BigEndian.AppendUint32(b, uint32(w))
	b = binary.BigEndian.AppendUint32(b, uint32(h))
	b = append(b, 8, 6, 0, 0, 0, 0, 0, 0, 0)
	for len(b) < size {
		b = append(b, 7)
	}
	return b
}

// poseLetter is a pose record signed by n with the fields and the body the test chooses, as a modified client sends it.
func poseLetter(t *testing.T, n *gNode, g string, seq, lamport uint64, ts int64, body []byte) *chatpb.PersonalMessageProto {
	t.Helper()
	cid := convlog.Group(g).ID
	e := &convlog.Event{Conv: cid[:], Author: n.pub[:], Seq: seq, Lamport: lamport, TsMs: ts, Kind: convlog.KindAvatar, Body: body}
	if err := convlog.Sign(e, func(m []byte) ([]byte, error) { return ed25519.Sign(n.priv, m), nil }); err != nil {
		t.Fatal(err)
	}
	raw, err := convlog.Encode(e)
	if err != nil {
		t.Fatal(err)
	}
	return &chatpb.PersonalMessageProto{ConvEvent: raw}
}

func avatarOf(t *testing.T, n *gNode, g string, who *gNode) (app.AvatarEntry, bool) {
	t.Helper()
	es, err := n.app.GroupAvatars(g)
	if err != nil {
		t.Fatalf("GroupAvatars: %v", err)
	}
	for _, e := range es {
		if e.Node == who.nodeHex() {
			return e, true
		}
	}
	return app.AvatarEntry{}, false
}

func TestAPoseSetByOneMemberIsTheSameSetOnTheOthers(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	rest, open := poseImage(64, 64, 900), poseImage(64, 64, 1400)
	first, err := alice.app.ChatHistory(ctx, app.ChatRef{Kind: app.KindGroup, ID: id}, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	before := len(first.Messages)
	if err := bob.app.GroupAvatarPose(ctx, id, 0, rest); err != nil {
		t.Fatalf("pose 0: %v", err)
	}
	if err := bob.app.GroupAvatarPose(ctx, id, 1, open); err != nil {
		t.Fatalf("pose 1: %v", err)
	}
	w.drain()
	for name, n := range map[string]*gNode{"alice": alice, "bob": bob, "carol": carol} {
		e, ok := avatarOf(t, n, id, bob)
		if !ok || !bytes.Equal(e.Poses[0], rest) || !bytes.Equal(e.Poses[1], open) {
			t.Fatalf("%s: bob's set is %+v (found %v)", name, len(e.Poses[0]), ok)
		}
	}
	if _, ok := avatarOf(t, alice, id, carol); ok {
		t.Fatal("carol has a set she never set")
	}
	// the pose is no message: the chat has what it had
	for _, n := range ns {
		page, err := n.app.ChatHistory(ctx, app.ChatRef{Kind: app.KindGroup, ID: id}, "", 50)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range page.Messages {
			if m.Text != "" && len(m.Text) > 0 && m.Text == string(rest) {
				t.Fatal("a pose is in the history")
			}
		}
		if n == alice && len(page.Messages) != before {
			t.Fatalf("history %d -> %d messages", before, len(page.Messages))
		}
	}
}

func TestAForgedPoseSetIsDroppedByTheReceiver(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	now := w.clk.Now().UnixMilli()
	seq := uint64(100)
	send := func(body []byte) {
		seq++
		alice.app.OnIncoming(ctx, bob.node, poseLetter(t, bob, id, seq, seq+400, now+int64(seq)*1000, body))
	}
	send(convlog.EncodeAvatarBody(0, poseImage(30000, 30000, 800)))
	send(convlog.EncodeAvatarBody(0, []byte("not a picture")))
	send(append([]byte{1, 9}, poseImage(32, 32, 500)...))
	for slot := 0; slot < 50; slot++ {
		send(append([]byte{1, byte(slot)}, poseImage(32, 32, 500)...))
	}
	e, ok := avatarOf(t, alice, id, bob)
	if !ok {
		t.Fatal("the valid poses of the sender are gone too")
	}
	n := 0
	for _, p := range e.Poses {
		if len(p) > 0 {
			n++
		}
	}
	if n != convlog.MaxAvatarPoses {
		t.Fatalf("%d poses held of 50 sent", n)
	}
	// the ten megabytes never become an event
	if _, err := convlog.Encode(&convlog.Event{Body: convlog.EncodeAvatarBody(0, poseImage(64, 64, 10<<20))}); err == nil {
		t.Fatal("a 10 MB event encodes")
	}
}

// The group's screen hears of a change as a group event of kind avatar, and an honest node refuses a bad pose of its
// own member without sending it.
func TestAnAvatarChangeTellsTheScreenAndBadPosesAreRefusedAtHome(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	got := make(chan app.GroupEvent, 8)
	cancel := alice.app.SubscribeGroupEvents(func(ev app.GroupEvent) {
		if ev.Kind == "avatar" {
			got <- ev
		}
	})
	defer cancel()
	if err := bob.app.GroupAvatarPose(ctx, id, 0, poseImage(16, 16, 300)); err != nil {
		t.Fatal(err)
	}
	w.drain()
	select {
	case ev := <-got:
		if ev.Group != id {
			t.Fatalf("event of group %q", ev.Group)
		}
	default:
		t.Fatal("the screen was not told")
	}
	for _, bad := range []struct {
		slot int
		img  []byte
	}{{6, poseImage(16, 16, 300)}, {0, poseImage(600, 600, 300)}, {0, []byte("text")}, {0, poseImage(64, 64, convlog.MaxPoseBytes+1)}} {
		if err := bob.app.GroupAvatarPose(ctx, id, bad.slot, bad.img); err == nil {
			t.Fatalf("slot %d of %d bytes was taken", bad.slot, len(bad.img))
		}
	}
	if err := bob.app.GroupAvatarPose(ctx, id, 0, nil); err != nil {
		t.Fatalf("taking a pose away: %v", err)
	}
}
