package chat

import (
	"bytes"
	"context"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// Somebody who holds only the signed objects of b writes in the name of b with queues of their own:
// the letter does not open, so it changes no address and is not told of as one with an introduction.
func TestALetterThatDoesNotOpenChangesNoAddress(t *testing.T) {
	e := newKenv(t)
	a, b, c := e.w.newPeer(), e.w.newPeer(), e.w.newPeer()
	// somebody else has a session with a: its ratchet messages look like those of anybody
	e.w.send(c, a, "hello")
	e.w.pass(c, 5*time.Second)
	e.dhtDown, e.direct = true, false
	d := e.dirFor(a.self.Node)
	real := introOf(t, b, 1)
	if err := d.Offer(b.self.Node, real); err != nil {
		t.Fatal(err)
	}
	forged := introOf(t, b, 1)
	forged.Private.Queue, forged.Recovery.Queue = bytes.Repeat([]byte{0x66}, 16), bytes.Repeat([]byte{0x77}, 16)
	forged.MeetSecret = bytes.Repeat([]byte{0x88}, 16)
	raw, err := objects.Marshal(&chatpb.Inner{Sender: b.self.Account, Device: b.self.DeviceKey, Id: randID(), Time: 1_800_000_000,
		Ratchet: mustEnc(t, c, a, "in the name of b"), Intro: forged})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := chatpb.ParseInner(raw); err != nil {
		t.Fatalf("the stand is wrong: %v", err)
	}
	env := sealRaw(t, a, a.self.Node, raw)
	if code, _ := a.svc.receive(context.Background(), env, 0); code == chatpb.StatusOK {
		t.Fatal("the stand is wrong: the forged letter opens")
	}
	got, ok := d.Introduced(b.self.Node)
	if !ok || got.Private.GetQueue()[0] != 1 || got.Recovery.GetQueue()[0] != 2 || got.Meet[0] != 3 {
		t.Fatalf("the addresses changed: %v %+v", ok, got)
	}
	if a.svc.TookIntro(env) {
		t.Fatal("a letter that did not open is told of as one with an introduction")
	}
}

// The version of our card counts as told once a letter that carried it is delivered: an envelope
// that was thrown away has told nobody.
func TestTheCardIsToldOnlyByADeliveredLetter(t *testing.T) {
	e := newKenv(t)
	var a *peer
	var own *chatpb.Intro
	base := e.w.tune
	e.w.tune = func(sc *ServiceConfig) {
		base(sc)
		self := sc.Self.Node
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
	if err := e.dirFor(a.self.Node).Offer(b.self.Node, introOf(t, b, 1)); err != nil {
		t.Fatal(err)
	}
	e.w.mu.Lock()
	e.w.down[b.self.Device] = true
	e.w.mu.Unlock()
	id := e.w.send(a, b, "not there yet")
	e.w.pass(a, 5*time.Second)
	eventually(t, "the letter is in the mailbox", func() bool { return status(a, id) == StateMailbox })
	told := func() bool { _, err := a.svc.cfg.Store.Get(toldKey(b.self.Node)); return err == nil }
	if told() {
		t.Fatal("told by a letter nobody has")
	}
	a.svc.mu.Lock()
	it := a.svc.items[id]
	a.svc.mu.Unlock()
	a.svc.set(it, StateDelivered, time.Time{})
	if !told() {
		t.Fatal("not told by a delivered letter")
	}
}
