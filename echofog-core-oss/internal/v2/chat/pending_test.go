package chat

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	chatcrypto "github.com/echofog/echofog-core/internal/v2/chat/crypto"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// A letter is acknowledged, remembered and receipted only after the application took it; until then
// its text is on disk, written before the ratchet moved.

// app makes Events.Message of every service built from now on fail while broken is set.
type app struct{ broken bool }

func (a *app) tune(w *world) {
	w.tune = func(sc *ServiceConfig) {
		take := sc.Events.Message
		sc.Events.Message = func(in Incoming) error {
			if a.broken {
				return errors.New("the application did not take it")
			}
			return take(in)
		}
	}
}

// boxed sends a letter to b, who cannot be reached directly, and returns its ID and envelope.
func boxedLetter(t *testing.T, w *world, a, b *peer, s string) ([16]byte, []byte) {
	t.Helper()
	w.down[b.self.Device] = true
	id := w.send(a, b, s)
	w.tick(a)
	box := w.mail[b.self.Node]
	if len(box) == 0 {
		t.Fatal("nothing was deposited")
	}
	env := box[len(box)-1]
	w.mail[b.self.Node] = nil
	return id, env
}

func TestALetterTheApplicationDidNotTakeStaysAndComesAfterARestart(t *testing.T) {
	w := newWorld(t)
	var h app
	h.tune(w)
	a, b := w.newPeer(), w.newPeer()
	id, env := boxedLetter(t, w, a, b, "must not be lost")

	h.broken = true
	if b.svc.ReceiveItem(context.Background(), env) {
		t.Fatal("acknowledged a letter the application did not take")
	}
	w.tick(b)
	if len(w.mail[a.self.Node]) != 0 {
		t.Fatal("a receipt went for a letter that was not taken")
	}
	if st, _ := a.svc.Status(id); st == StateDelivered {
		t.Fatal("delivered before it was taken")
	}

	h.broken = false
	b.restart()
	w.tick(b) // the text on disk is handed over again, without the relay
	if got := b.texts(); len(got) != 1 || got[0] != "must not be lost" {
		t.Fatalf("after the restart b has %v", got)
	}
	// the relay still has the copy: it is acknowledged now and not shown twice
	if !b.svc.ReceiveItem(context.Background(), env) {
		t.Fatal("the copy of a taken letter is not acknowledged")
	}
	if got := b.texts(); len(got) != 1 {
		t.Fatalf("shown twice: %v", got)
	}
	w.tick(b)
	w.drain(a)
	if st, _ := a.svc.Status(id); st != StateDelivered {
		t.Fatalf("status %v, want delivered", st)
	}
	// the session went on: the next letter opens
	w.down[b.self.Device] = false
	w.send(a, b, "next")
	w.tick(a)
	if got := b.texts(); len(got) != 2 || got[1] != "next" {
		t.Fatalf("b has %v", got)
	}
}

func TestALetterTheApplicationDidNotTakeIsTakenFromTheRelayAgain(t *testing.T) {
	w := newWorld(t)
	var h app
	h.tune(w)
	a, b := w.newPeer(), w.newPeer()
	_, first := boxedLetter(t, w, a, b, "first")
	if !b.svc.ReceiveItem(context.Background(), first) {
		t.Fatal("first not taken")
	}
	w.tick(b)
	w.drain(a) // a has the receipt: the next letters are ratchet messages
	_, env := boxedLetter(t, w, a, b, "second")

	h.broken = true
	for range 2 {
		if b.svc.ReceiveItem(context.Background(), env) {
			t.Fatal("acknowledged a letter the application did not take")
		}
	}
	h.broken = false
	if !b.svc.ReceiveItem(context.Background(), env) {
		t.Fatal("not taken from the relay the third time")
	}
	if got := b.texts(); strings.Join(got, ",") != "first,second" {
		t.Fatalf("b has %v", got)
	}
}

func TestADeliverTheApplicationDidNotTakeIsNotDelivered(t *testing.T) {
	w := newWorld(t)
	var h app
	h.tune(w)
	a, b := w.newPeer(), w.newPeer()
	w.mailDown = true // the direct way alone
	h.broken = true
	id := w.send(a, b, "direct")
	w.tick(a)
	if st, _ := a.svc.Status(id); st == StateDelivered {
		t.Fatal("DELIVERED said OK for a letter the application did not take")
	}
	h.broken = false
	b.restart()
	w.tick(b)
	if got := b.texts(); len(got) != 1 || got[0] != "direct" {
		t.Fatalf("after the restart b has %v", got)
	}
	// the sender asks again with the same envelope: a duplicate, and so delivered
	w.clock.Add(backoff(0) + 1)
	w.tick(a)
	if st, _ := a.svc.Status(id); st != StateDelivered {
		t.Fatalf("status %v, want delivered", st)
	}
	if got := b.texts(); len(got) != 1 {
		t.Fatalf("shown twice: %v", got)
	}
}

// diskKV fails the writes of pending texts while full is set.
type diskKV struct {
	store.KV
	full *bool
}

func (d diskKV) Put(k, v []byte) error {
	if *d.full && strings.HasPrefix(string(k), pendingPrefix) {
		return errors.New("disk full")
	}
	return d.KV.Put(k, v)
}

func TestALetterThatCannotBeWrittenDownIsLeftAtTheRelay(t *testing.T) {
	w := newWorld(t)
	var full bool
	w.tune = func(sc *ServiceConfig) { sc.Store = diskKV{sc.Store, &full} }
	a, b := w.newPeer(), w.newPeer()
	_, env := boxedLetter(t, w, a, b, "wait for room")
	full = true
	if b.svc.ReceiveItem(context.Background(), env) {
		t.Fatal("acknowledged a letter that is nowhere")
	}
	if got := b.texts(); len(got) != 0 {
		t.Fatalf("handed over without being written down: %v", got)
	}
	full = false
	if !b.svc.ReceiveItem(context.Background(), env) {
		t.Fatal("not taken once there is room: the ratchet moved without the text")
	}
	if got := b.texts(); len(got) != 1 || got[0] != "wait for room" {
		t.Fatalf("b has %v", got)
	}
}

func TestADuplicateIsReceiptedAgain(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	id, env := boxedLetter(t, w, a, b, "receipt lost")
	w.down[a.self.Device] = true
	if got := b.svc.Receive(context.Background(), env); got != chatpb.StatusOK {
		t.Fatal(got)
	}
	w.tick(b)
	w.mail[a.self.Node] = nil // the receipt is lost
	if got := b.svc.Receive(context.Background(), env); got != chatpb.StatusDuplicate {
		t.Fatal(got)
	}
	w.tick(b)
	w.drain(a)
	if st, _ := a.svc.Status(id); st != StateDelivered {
		t.Fatalf("status %v, want delivered by the second receipt", st)
	}
}

func TestCallSignalsOfABatchAreHandedOverFirst(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	_, one := boxedLetter(t, w, a, b, "one")
	if !b.svc.ReceiveItem(context.Background(), one) {
		t.Fatal("not taken")
	}
	w.tick(b)
	w.drain(a)
	_, two := boxedLetter(t, w, a, b, "two")
	call := &chatpb.PersonalMessageProto{Timestamp: 1_800_000_000, Call: &chatpb.CallSignal{CallId: "0123456789abcdef", Kind: chatpb.CallKind_CALL_KIND_INVITE, Coordinator: a.self.Device[:]}}
	if _, err := a.svc.Send(context.Background(), b.self.Node, call); err != nil {
		t.Fatal(err)
	}
	w.tick(a)
	ring := w.mail[b.self.Node][0]
	acks := b.svc.ReceiveBatch(context.Background(), [][]byte{two, ring, two, []byte("junk")})
	if len(acks) != 4 || !acks[0] || !acks[1] || !acks[2] || !acks[3] {
		t.Fatalf("acks %v", acks)
	}
	if len(b.inbox) != 3 || b.inbox[1].Message.GetCall() == nil || b.inbox[2].Message.Text != "two" {
		t.Fatalf("order: %v", b.texts())
	}
}

// dying saves the text and then ends before the session is saved, while die is set: what is left on
// disk when a process is killed between the two, or when the session cannot be written.
type dying struct {
	Crypto
	die *bool
}

func (d dying) cut(persist chatcrypto.PersistFunc) chatcrypto.PersistFunc {
	return func(device, id, plain []byte) error {
		if err := persist(device, id, plain); err != nil || !*d.die {
			return err
		}
		return errors.New("ended before the session was saved")
	}
}

func (d dying) AcceptPersist(sender *objects.Prekeys, dl *objects.DeviceList, id, init []byte, persist chatcrypto.PersistFunc) ([]byte, error) {
	return d.Crypto.AcceptPersist(sender, dl, id, init, d.cut(persist))
}

func TestALetterWhoseSessionWasNotSavedIsOpenedAgainByItsCopy(t *testing.T) {
	w := newWorld(t)
	var die bool
	w.tune = func(sc *ServiceConfig) { sc.Crypto = dying{sc.Crypto, &die} }
	a, b := w.newPeer(), w.newPeer()
	id, env := boxedLetter(t, w, a, b, "between the two")

	die = true
	if b.svc.ReceiveItem(context.Background(), env) {
		t.Fatal("acknowledged a letter whose session is not saved")
	}
	if b.svc.ReceiveItem(context.Background(), env) {
		t.Fatal("acknowledged the copy although its session is not saved either")
	}
	die = false
	b.restart()
	w.tick(b)
	if got := b.texts(); len(got) != 1 || got[0] != "between the two" {
		t.Fatalf("after the restart b has %v", got)
	}
	// shown is not yet remembered: the copy is opened, and that saves the session
	if got := b.svc.Receive(context.Background(), env); got != chatpb.StatusOK {
		t.Fatalf("the copy: %v, want it opened", got)
	}
	if got := b.texts(); len(got) != 1 {
		t.Fatalf("shown twice: %v", got)
	}
	w.tick(b)
	w.drain(a)
	if st, _ := a.svc.Status(id); st != StateDelivered {
		t.Fatalf("status %v, want delivered", st)
	}
	// the copy made the session: the next letter opens
	w.down[b.self.Device] = false
	w.send(a, b, "next")
	w.tick(a)
	if got := b.texts(); len(got) != 2 || got[1] != "next" {
		t.Fatalf("b has %v", got)
	}
}

// A letter that was shown and whose copy never comes is not kept in the clear for ever.
func TestAHandedLetterIsErasedAfterAWeek(t *testing.T) {
	w := newWorld(t)
	var die bool
	var disks []store.KV
	w.tune = func(sc *ServiceConfig) {
		disks = append(disks, sc.Store)
		sc.Crypto = dying{sc.Crypto, &die}
	}
	a, b := w.newPeer(), w.newPeer()
	_, env := boxedLetter(t, w, a, b, "no copy")
	die = true
	if b.svc.ReceiveItem(context.Background(), env) {
		t.Fatal("acknowledged")
	}
	die = false
	b.restart()
	w.tick(b)
	disk := disks[len(disks)-1]
	kept := func() int {
		page, err := disk.Scan([]byte(pendingPrefix), 10)
		if err != nil {
			t.Fatal(err)
		}
		return len(page)
	}
	if got := b.texts(); len(got) != 1 || kept() != 1 {
		t.Fatalf("shown %v, %d kept", got, kept())
	}
	w.clock.Add(6 * 24 * time.Hour)
	w.tick(b)
	if kept() != 1 {
		t.Fatal("erased before the week is over")
	}
	w.clock.Add(24*time.Hour + time.Minute)
	w.tick(b)
	if kept() != 0 {
		t.Fatal("the text is still kept after a week")
	}
	if got := b.texts(); len(got) != 1 {
		t.Fatalf("shown again: %v", got)
	}
}

// keysFail is a Crypto whose sealing keys cannot be read or written for now.
type keysFail struct{ Crypto }

func (keysFail) OpenEnvelope([32]byte, []byte) ([]byte, error) {
	return nil, errors.New("disk full")
}

func TestALetterStaysWhileTheSealingKeysCannotBeKept(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	_, env := boxedLetter(t, w, a, b, "on the day of a rotation")

	good := b.svc.cfg.Crypto
	b.svc.cfg.Crypto = keysFail{good}
	if b.svc.ReceiveItem(context.Background(), env) {
		t.Fatal("a letter that could not be opened for now was acknowledged")
	}
	b.svc.cfg.Crypto = good
	if !b.svc.ReceiveItem(context.Background(), env) || len(b.inbox) != 1 {
		t.Fatalf("it comes again: %d taken", len(b.inbox))
	}
}
