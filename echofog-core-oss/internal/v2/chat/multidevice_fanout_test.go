package chat

import (
	"bytes"
	"context"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/secret"
)

// secondDevice adds a device to the account of p: its own device key and store, the account key of p,
// and a device list of both that every peer of the world reads.
func (w *world) secondDevice(p *peer) *peer {
	t := w.t
	t.Helper()
	dev, err := identity.NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dev.Destroy)
	now := w.clock.Now()
	raw, err := p.tw.Account.SealDeviceList(uint64(now.Unix())+1, uint64(now.Add(identity.DeviceListLifetime).Unix()), []identity.DeviceEntry{
		{Key: p.tw.Device.Public(), Added: now, Primary: true},
		{Key: dev.Public(), Added: now},
	})
	if err != nil {
		t.Fatal(err)
	}
	dl, err := objects.VerifyDeviceList(raw, now)
	if err != nil {
		t.Fatal(err)
	}
	k := make([]byte, 32)
	copy(k, p.self.Account)
	k[0] ^= 0x5a
	q := &peer{w: w, tw: &identity.Throwaway{Account: p.tw.Account, Device: dev}, key: secret.New(k), dir: t.TempDir(), dl: dl,
		status: map[[16]byte]State{}, delivered: map[[16]byte]int{},
		self: Self{Node: p.self.Node, Device: dev.ID(), Account: p.self.Account, DeviceKey: dev.Public()}}
	t.Cleanup(func() { q.close(); q.key.Destroy() })
	q.open()
	p.dl = dl
	w.mu.Lock()
	if w.more == nil {
		w.more = map[[32]byte][]*peer{}
	}
	w.more[p.self.Node] = append(w.more[p.self.Node], q)
	w.byDev[q.self.Device] = q
	w.mu.Unlock()
	return q
}

// twoDeviceWorld is a, who deposits into per-device queues kept in dir, and b1 and b2 of one account.
func twoDeviceWorld(t *testing.T) (w *world, a, b1, b2 *peer, m *anchors, dir *MemMailDirectory) {
	t.Helper()
	w = newWorld(t)
	dir = NewMemMailDirectory()
	m = &anchors{mailFake: mailFake{w: w}, refuse: map[byte]error{}, put: map[byte][][]byte{}}
	w.tune = func(sc *ServiceConfig) { sc.Mail, sc.MailDir, sc.Reach = m, dir, m }
	a = w.newPeer()
	w.tune = nil
	b1 = w.newPeer()
	b2 = w.secondDevice(b1)
	far := time.Unix(1_900_000_000, 0)
	_ = dir.Put(MailDeviceKey(b1.self.Node, b1.self.Device), MailTarget{Relay: [32]byte{1}, Queue: [16]byte{1}, NotAfter: far})
	_ = dir.Put(MailDeviceKey(b1.self.Node, b2.self.Device), MailTarget{Relay: [32]byte{2}, Queue: [16]byte{2}, NotAfter: far})
	return
}

// A message to an account of two devices reaches both: the online one at once, the one that is away
// from its own queue when it is back; the sender is told "delivered" once.
func TestAMessageReachesEveryDeviceOfTheAccount(t *testing.T) {
	w, a, b1, b2, m, _ := twoDeviceWorld(t)
	w.down[b2.self.Device] = true
	id := w.send(a, b1, "to both")
	w.later(a, 0)
	w.later(a, 0) // the copy for the other device is made in the first pass and due in the next
	if got := b1.texts(); len(got) != 1 || got[0] != "to both" {
		t.Fatalf("the online device got %v", got)
	}
	if st, _ := a.svc.Status(id); st != StateDelivered {
		t.Fatalf("status %v after the receipt of the online device", st)
	}
	if len(m.at(2)) != 1 {
		t.Fatalf("%d envelopes in the queue of the device that is away", len(m.at(2)))
	}
	if len(m.at(1)) != 0 {
		t.Fatal("the online device's queue got a copy of what it was handed directly")
	}
	// the device that was away comes back and reads its queue
	if st := b2.svc.Receive(context.Background(), m.at(2)[0]); st != chatpb.StatusOK {
		t.Fatalf("the offline device: %d", st)
	}
	if got := b2.texts(); len(got) != 1 || got[0] != "to both" {
		t.Fatalf("the device that was away got %v", got)
	}
	w.later(a, time.Minute)
	if n := a.delivered[id]; n != 1 {
		t.Fatalf("the sender was told delivered %d times", n)
	}
}

// With both devices away each queue holds the envelope of its own device, and only that one opens.
func TestEachDeviceQueueHoldsTheEnvelopeOfItsDevice(t *testing.T) {
	w, a, b1, b2, m, _ := twoDeviceWorld(t)
	w.down[b1.self.Device], w.down[b2.self.Device] = true, true
	id := w.send(a, b1, "per device")
	w.later(a, 0)
	w.later(a, 0)
	if len(m.at(1)) != 1 || len(m.at(2)) != 1 {
		t.Fatalf("queues hold %d and %d envelopes, want one each", len(m.at(1)), len(m.at(2)))
	}
	if st, _ := a.svc.Status(id); st != StateMailbox {
		t.Fatalf("status %v", st)
	}
	if st := b2.svc.Receive(context.Background(), m.at(1)[0]); st == chatpb.StatusOK {
		t.Fatal("the second device opened the envelope of the first")
	}
	if st := b1.svc.Receive(context.Background(), m.at(1)[0]); st != chatpb.StatusOK {
		t.Fatalf("the first device could not open its own envelope: %d", st)
	}
	if st := b2.svc.Receive(context.Background(), m.at(2)[0]); st != chatpb.StatusOK {
		t.Fatalf("the second device could not open its own envelope: %d", st)
	}
}

// One device without a queue of its own is not given the queue of another: its envelope waits.
func TestADeviceWithoutAQueueIsNotGivenTheQueueOfAnother(t *testing.T) {
	w, a, b1, b2, m, dir := twoDeviceWorld(t)
	dir.Delete(MailDeviceKey(b1.self.Node, b2.self.Device))
	_ = dir.Put(b1.self.Node, MailTarget{Relay: [32]byte{1}, Queue: [16]byte{1}, NotAfter: time.Unix(1_900_000_000, 0)})
	w.down[b1.self.Device], w.down[b2.self.Device] = true, true
	w.send(a, b1, "no address for the second")
	w.later(a, 0)
	w.later(a, 0)
	if len(m.at(1)) != 1 {
		t.Fatalf("%d envelopes for the first device", len(m.at(1)))
	}
	if len(m.at(2)) != 0 {
		t.Fatal("deposited for a device that has no queue")
	}
}

// What a device announces is kept for the device, and the newest of the account stays as it was.
func TestAnAnnouncedQueueIsKeptPerDevice(t *testing.T) {
	w, a, b1, b2, _, dir := twoDeviceWorld(t)
	exp := w.clock.Now().Add(48 * time.Hour)
	_ = dir.Put(MailDeviceKey(b1.self.Node, b2.self.Device), MailTarget{Relay: [32]byte{2}, Queue: [16]byte{2}, NotAfter: w.clock.Now().Add(24 * time.Hour)})
	if err := b2.svc.AnnounceQueue(a.self.Node, mailbox.QueueRef{Relay: [32]byte{7}, Queue: [16]byte{7}, Expires: exp}, nil); err != nil {
		t.Fatal(err)
	}
	w.tick(b2)
	b2.svc.Wait()
	got, ok := dir.Get(MailDeviceKey(b2.self.Node, b2.self.Device))
	if !ok || got.Queue != [16]byte{7} {
		t.Fatalf("the queue of the device: %v %v", got, ok)
	}
	if _, ok := dir.Get(MailDeviceKey(b1.self.Node, b1.self.Device)); !ok {
		t.Fatal("the queue of the other device was dropped")
	}
	if acct, ok := dir.Get(b2.self.Node); !ok || acct.Queue != [16]byte{7} {
		t.Fatalf("the queue of the account: %v %v", acct, ok)
	}
}

// A book that knows queues of accounts only: no envelope for a device of a two-device account is put
// there, where another device would take it and drop it.
func TestACopyIsNotPutIntoTheQueueOfTheAccount(t *testing.T) {
	w := newWorld(t)
	m := &anchors{mailFake: mailFake{w: w}, refuse: map[byte]error{}, put: map[byte][][]byte{},
		book: PeerAddresses{Private: []MailTarget{queue(1)}}}
	w.tune = func(sc *ServiceConfig) { sc.Mail, sc.Addresses, sc.Reach = m, m, m }
	a := w.newPeer()
	w.tune = nil
	b1 := w.newPeer()
	b2 := w.secondDevice(b1)
	w.down[b1.self.Device], w.down[b2.self.Device] = true, true
	w.send(a, b1, "one queue")
	w.later(a, 0)
	w.later(a, 0)
	if n := len(m.at(1)); n != 0 {
		t.Fatalf("%d envelopes in the queue of the account, want none", n)
	}
}

// The second device confirms while the first is away: the message is delivered, and the envelope of
// the first is still looked after in its own queue.
func TestTheConfirmationOfOneDeviceDoesNotStopTheEnvelopeOfAnother(t *testing.T) {
	w, a, b1, b2, m, _ := twoDeviceWorld(t)
	w.down[b1.self.Device] = true
	id := w.send(a, b1, "the second answers")
	w.later(a, 0)
	w.later(a, 0)
	if got := b2.texts(); len(got) != 1 {
		t.Fatalf("the online device got %v", got)
	}
	if st, _ := a.svc.Status(id); st != StateDelivered {
		t.Fatalf("status %v", st)
	}
	n := len(m.at(1))
	if n != 1 {
		t.Fatalf("%d envelopes in the queue of the device that is away", n)
	}
	w.later(a, 25*time.Hour)
	if len(m.at(1)) != n+1 {
		t.Fatalf("the envelope of the first device was given up: %d deposits", len(m.at(1)))
	}
	if st := b1.svc.Receive(context.Background(), m.at(1)[0]); st != chatpb.StatusOK {
		t.Fatalf("the first device: %d", st)
	}
	if a.delivered[id] != 1 {
		t.Fatalf("told delivered %d times", a.delivered[id])
	}
}

// The copy for a device that has announced no queue waits with the sender, and goes as soon as the
// announcement comes, however long its pauses have grown.
func TestAWaitingCopyGoesWhenTheDeviceAnnouncesItsQueue(t *testing.T) {
	w, a, b1, b2, m, dir := twoDeviceWorld(t)
	dir.Delete(MailDeviceKey(b1.self.Node, b2.self.Device))
	w.down[b2.self.Device] = true
	id := w.send(a, b1, "when you say where")
	for range 12 {
		w.later(a, 10*time.Minute)
	}
	if st, _ := a.svc.Status(id); st != StateDelivered {
		t.Fatalf("status %v: the first device has it", st)
	}
	if len(m.at(7)) != 0 {
		t.Fatal("deposited before the announcement")
	}
	exp := w.clock.Now().Add(48 * time.Hour)
	if err := b2.svc.AnnounceQueue(a.self.Node, mailbox.QueueRef{Relay: [32]byte{7}, Queue: [16]byte{7}, Expires: exp}, nil); err != nil {
		t.Fatal(err)
	}
	w.tick(b2)
	b2.svc.Wait()
	w.later(a, 0)
	if len(m.at(7)) != 1 {
		t.Fatalf("%d envelopes in the announced queue", len(m.at(7)))
	}
	if st := b2.svc.Receive(context.Background(), m.at(7)[0]); st != chatpb.StatusOK {
		t.Fatalf("the second device: %d", st)
	}
	if got := b2.texts(); len(got) != 1 || got[0] != "when you say where" {
		t.Fatalf("the second device got %v", got)
	}
}

// With several devices the queue of the account may be that of any of them: the first device is not
// given it either, its envelope waits for its own queue.
func TestTheFirstDeviceIsNotGivenTheQueueOfTheAccount(t *testing.T) {
	w, a, b1, b2, m, dir := twoDeviceWorld(t)
	dir.Delete(MailDeviceKey(b1.self.Node, b1.self.Device))
	// the account's queue is the one the second device announced last
	_ = dir.Put(b1.self.Node, MailTarget{Relay: [32]byte{2}, Queue: [16]byte{2}, NotAfter: time.Unix(1_900_000_000, 0)})
	w.down[b1.self.Device], w.down[b2.self.Device] = true, true
	w.send(a, b1, "not into the other's queue")
	w.later(a, 0)
	w.later(a, 0)
	if n := len(m.at(2)); n != 1 {
		t.Fatalf("%d envelopes in the queue of the second device, want its own only", n)
	}
}

// The queue an introduction names is that of the device that introduced itself.
func TestAnIntroductionNamesTheQueueOfItsDevice(t *testing.T) {
	w := newWorld(t)
	b1 := w.newPeer()
	b2 := w.secondDevice(b1)
	e := &kenv{w: w, books: map[[32]byte]*objects.CardBook{}, kvs: map[[32]byte]*memKV{}, dirs: map[[32]byte]*KnownDir{}}
	d := e.dirFor([32]byte{0xa})
	for i, p := range []*peer{b1, b2} {
		in := introOf(t, p, 5)
		in.Private.Queue = bytes.Repeat([]byte{byte(i + 1)}, 16)
		if err := d.Offer(b1.self.Node, in); err != nil {
			t.Fatal(err)
		}
	}
	for i, p := range []*peer{b1, b2} {
		got, ok := d.IntroducedBy(b1.self.Node, p.self.Device)
		if !ok || got.Private.GetQueue()[0] != byte(i+1) {
			t.Fatalf("device %d: %v %v", i+1, got.Private, ok)
		}
	}
}

// The second device reads the letter from its mailbox and its receipt names the message: the message
// is delivered, and the envelope of the first device is not given up for it.
func TestAReceiptOfAnotherDeviceFromTheMailboxDoesNotStopTheFirst(t *testing.T) {
	w, a, b1, b2, m, _ := twoDeviceWorld(t)
	w.down[b1.self.Device], w.down[b2.self.Device] = true, true
	id := w.send(a, b1, "receipt by mail")
	w.later(a, 0)
	w.later(a, 0)
	if len(m.at(1)) != 1 || len(m.at(2)) != 1 {
		t.Fatalf("queues %d and %d", len(m.at(1)), len(m.at(2)))
	}
	if !b2.svc.ReceiveItem(context.Background(), m.at(2)[0]) {
		t.Fatal("the second device did not take its letter")
	}
	w.tick(b2) // the receipt goes to a
	b2.svc.Wait()
	if st, _ := a.svc.Status(id); st != StateDelivered {
		t.Fatalf("status %v after the receipt of the second device", st)
	}
	w.later(a, 25*time.Hour)
	if len(m.at(1)) != 2 {
		t.Fatalf("the envelope of the first device: %d deposits, want it laid down again", len(m.at(1)))
	}
	if a.delivered[id] != 1 {
		t.Fatalf("told delivered %d times", a.delivered[id])
	}
}

// The copies are not messages of the user: no status of theirs is told.
func TestNoStatusOfACopyIsTold(t *testing.T) {
	w, a, b1, b2, _, _ := twoDeviceWorld(t)
	w.down[b1.self.Device], w.down[b2.self.Device] = true, true
	id := w.send(a, b1, "one message")
	w.later(a, 0)
	w.later(a, 0)
	w.later(a, 25*time.Hour)
	a.evMu.Lock()
	defer a.evMu.Unlock()
	for got := range a.status {
		if got != id {
			t.Fatalf("a status of %x, which is not the message %x", got[:4], id[:4])
		}
	}
}

// The directory of the node answers with the keys of every device it holds, not of one: without them
// there is nothing to seal a copy for. An introduction older than the newest still gives its keys.
func TestTheDirectoryAnswersWithTheKeysOfEveryDevice(t *testing.T) {
	w := newWorld(t)
	b1 := w.newPeer()
	b2 := w.secondDevice(b1)
	for name, seqs := range map[string][2]uint64{"newer second": {5, 6}, "older second": {6, 5}} {
		t.Run(name, func(t *testing.T) {
			e := &kenv{w: w, bundleN: map[[32]byte]int{}, books: map[[32]byte]*objects.CardBook{}, kvs: map[[32]byte]*memKV{}, dirs: map[[32]byte]*KnownDir{}, dhtDown: true}
			d := e.dirFor([32]byte{0xa})
			for i, p := range []*peer{b1, b2} {
				if err := d.Offer(b1.self.Node, introOf(t, p, seqs[i])); err != nil {
					t.Fatal(err)
				}
			}
			res, err := d.Resolve(context.Background(), b1.self.Node)
			if err != nil {
				t.Fatal(err)
			}
			got := map[[32]byte]bool{}
			for _, pk := range res.Prekeys {
				got[pk.DeviceID] = true
			}
			if len(res.Prekeys) != 2 || !got[b1.self.Device] || !got[b2.self.Device] {
				t.Fatalf("%d sets of prekeys: %v", len(res.Prekeys), got)
			}
		})
	}
}

// An invitation of a call reaches every device of the account, not the first listed one alone.
func TestACallSignalReachesEveryDeviceOfTheAccount(t *testing.T) {
	w, a, b1, b2, m, _ := twoDeviceWorld(t)
	w.down[b1.self.Device], w.down[b2.self.Device] = true, true
	if _, err := a.svc.SendCall(b1.self.Node, invite("call_both")); err != nil {
		t.Fatal(err)
	}
	w.later(a, 0)
	w.later(a, 0)
	if len(m.at(1)) == 0 || len(m.at(2)) == 0 {
		t.Fatalf("queues hold %d and %d envelopes, want the invitation in each", len(m.at(1)), len(m.at(2)))
	}
}
