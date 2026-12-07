package chat

import (
	"context"
	"crypto/rand"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/secret"
)

// newSibling adds a second device to the account of p: the same account key, a device key of its own, and a device list
// that holds both. p lists it too.
func (w *world) newSibling(p *peer) *peer {
	t := w.t
	t.Helper()
	dev, err := identity.NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dev.Destroy)
	raw, err := p.tw.Account.IssueDeviceListFor(p.dl, dev.Public(), w.clock.Now(), false)
	if err != nil {
		t.Fatal(err)
	}
	dl, err := objects.VerifyDeviceList(raw, w.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	tw := &identity.Throwaway{Account: p.tw.Account, Device: dev}
	sb := &peer{w: w, tw: tw, key: secret.New(k), dir: t.TempDir(), dl: dl, status: map[[16]byte]State{}, delivered: map[[16]byte]int{},
		self: Self{Node: p.self.Node, Device: dev.ID(), Account: p.self.Account, DeviceKey: dev.Public()}}
	t.Cleanup(func() { sb.close(); sb.key.Destroy() })
	sb.open()
	w.mu.Lock()
	w.byDev[sb.self.Device] = sb
	w.mu.Unlock()
	p.dl = dl
	p.sibs = append(p.sibs, sb)
	for _, o := range p.sibs {
		o.dl = dl
	}
	return sb
}

func ownCopy(text string) *chatpb.PersonalMessageProto {
	return &chatpb.PersonalMessageProto{Text: text, Timestamp: 1_800_000_000, Metadata: "fogself1:x"}
}

// What a device writes for its own account goes to the other devices of it, and to nobody else: not the account's mailbox,
// where the first device to fetch would take what another device sealed.
func TestAnOwnCopyGoesToTheOtherDeviceOnly(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	a2 := w.newSibling(a)
	if n := a.svc.SendOwn(ownCopy("mine"), time.Hour); n != 1 {
		t.Fatalf("%d devices queued, want 1", n)
	}
	w.tick(a)
	if got := a2.texts(); len(got) != 1 || got[0] != "mine" {
		t.Fatalf("the other device got %v", got)
	}
	in := a2.inbox[0]
	if in.From != a.self.Node || in.Device != a.self.Device {
		t.Fatalf("it came from %x device %x", in.From[:4], in.Device[:4])
	}
	if len(a.inbox) != 0 || len(b.inbox) != 0 {
		t.Fatal("a copy went to this device or to a contact")
	}
	w.mu.Lock()
	boxed := len(w.mail)
	w.mu.Unlock()
	if boxed != 0 {
		t.Fatal("a copy to a device went to a mailbox")
	}
	w.tick(a, a2)
	if st := a.svc.Stats(); st.Outbox != 0 {
		t.Fatalf("outbox of the sender: %+v", st)
	}
	if st := a2.svc.Stats(); st.Outbox != 0 {
		t.Fatalf("the receiver sent a receipt for it: %+v", st)
	}
}

// A device that cannot be reached is waited for, not deposited into a mailbox; when it comes, the copy goes. A copy
// that is old by then is dropped.
func TestAnOwnCopyWaitsForTheDeviceAndEnds(t *testing.T) {
	w := newWorld(t)
	a := w.newPeer()
	a2 := w.newSibling(a)
	w.down[a2.self.Device] = true
	a.svc.SendOwn(ownCopy("later"), time.Hour)
	w.tick(a)
	w.mu.Lock()
	boxed := len(w.mail)
	w.mu.Unlock()
	if boxed != 0 || len(a2.inbox) != 0 {
		t.Fatalf("boxed %d, delivered %d", boxed, len(a2.inbox))
	}
	delete(w.down, a2.self.Device)
	a.svc.RetryNow(&a.self.Node)
	w.tick(a)
	if got := a2.texts(); len(got) != 1 {
		t.Fatalf("after the way came: %v", got)
	}
	// and one that is not delivered in its hour is gone
	w.down[a2.self.Device] = true
	a.svc.SendOwn(ownCopy("old"), time.Minute)
	w.tick(a)
	w.clock.Add(2 * time.Hour)
	w.tick(a)
	if st := a.svc.Stats(); st.Outbox != 0 {
		t.Fatalf("a copy that ended is kept: %+v", st)
	}
}

// A lone device has nobody to copy to.
func TestAnOwnCopyOfALoneDeviceGoesNowhere(t *testing.T) {
	w := newWorld(t)
	a := w.newPeer()
	if n := a.svc.SendOwn(ownCopy("x"), time.Hour); n != 0 {
		t.Fatalf("%d queued", n)
	}
	if st := a.svc.Stats(); st.Outbox != 0 {
		t.Fatalf("%+v", st)
	}
	_ = context.Background
}

type noCards struct{}

func (noCards) Peer([32]byte) (*dht.Resolved, []MailTarget, bool) { return nil, nil, false }
func (noCards) Writer([32]byte, []byte) (*dht.Resolved, bool)     { return nil, false }
func (noCards) Lost([32]byte)                                     {}

// A device that gave no card is not looked for elsewhere and not tried again and again.
func TestADeviceWithoutACardIsWaitedForNotHunted(t *testing.T) {
	w := newWorld(t)
	a := w.newPeer()
	a2 := w.newSibling(a)
	a.svc.cfg.OwnPeers = noCards{}
	if n := a.svc.SendOwn(ownCopy("mine"), 2*time.Hour); n != 1 {
		t.Fatalf("%d devices queued, want 1", n)
	}
	w.tick(a)
	if got := a2.texts(); len(got) != 0 {
		t.Fatalf("it went without a card: %v", got)
	}
	a.svc.mu.Lock()
	defer a.svc.mu.Unlock()
	for _, it := range a.svc.items {
		if rest := time.Unix(0, it.Next).Sub(a.svc.cfg.Now()); len(it.Only) == 32 && rest < 30*time.Minute {
			t.Fatalf("tried again in %s", rest)
		}
	}
}

// A copy for one device goes only to another device of the signed list.
func TestACopyForOneDeviceGoesOnlyToAListedOne(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	a2 := w.newSibling(a)
	if a.svc.SendOwnTo(b.self.Device, ownCopy("stranger"), time.Hour) || a.svc.SendOwnTo(a.self.Device, ownCopy("self"), time.Hour) {
		t.Fatal("a copy was queued for a device that is not another one of the account")
	}
	if !a.svc.SendOwnTo(a2.self.Device, ownCopy("one"), time.Hour) {
		t.Fatal("the other device was refused")
	}
	w.tick(a)
	if got := a2.texts(); len(got) != 1 || got[0] != "one" {
		t.Fatalf("the other device got %v", got)
	}
	if got := b.texts(); len(got) != 0 {
		t.Fatalf("somebody else got %v", got)
	}
}

// The copies follow the device list at once: nothing is queued for a device that has just left it, and one that has
// just come is written to without a wait.
func TestOwnCopiesFollowTheListAtOnce(t *testing.T) {
	w := newWorld(t)
	a := w.newPeer()
	a2 := w.newSibling(a)
	listed := [][32]byte{a.self.Device, a2.self.Device}
	a.svc.cfg.OwnDevices = func() [][32]byte { return listed }
	if n := a.svc.SendOwn(ownCopy("before"), time.Hour); n != 1 {
		t.Fatalf("%d queued, want 1", n)
	}
	w.clock.Add(time.Second)
	listed = [][32]byte{a.self.Device}
	if n := a.svc.SendOwn(ownCopy("after"), time.Hour); n != 0 {
		t.Fatalf("%d queued for a device that left the list", n)
	}
	w.clock.Add(time.Second)
	listed = [][32]byte{a.self.Device, a2.self.Device}
	if n := a.svc.SendOwn(ownCopy("again"), time.Hour); n != 1 {
		t.Fatalf("%d queued for a device that came back, want 1", n)
	}
}

// A copy that was waiting for a device when it left the list never reaches it; the device that stays gets its own.
func TestACopyWaitingForARemovedDeviceNeverReachesIt(t *testing.T) {
	w := newWorld(t)
	a := w.newPeer()
	gone := w.newSibling(a)
	stays := w.newSibling(a)
	w.mu.Lock()
	w.down[gone.self.Device], w.down[stays.self.Device] = true, true
	w.mu.Unlock()
	if n := a.svc.SendOwn(ownCopy("later"), 24*time.Hour); n != 2 {
		t.Fatalf("%d queued, want 2", n)
	}
	w.tick(a)
	raw, err := a.tw.Account.IssueDeviceList(nil, a.tw.Device, w.clock.Now(), false)
	if err != nil {
		t.Fatal(err)
	}
	only, err := objects.VerifyDeviceList(raw, w.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	if raw, err = a.tw.Account.IssueDeviceListFor(only, stays.tw.Device.Public(), w.clock.Now(), false); err != nil {
		t.Fatal(err)
	}
	if a.dl, err = objects.VerifyDeviceList(raw, w.clock.Now()); err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	w.down = map[[32]byte]bool{}
	w.mu.Unlock()
	for i := 0; i < 5; i++ {
		w.clock.Add(time.Hour)
		w.tick(a)
	}
	if got := gone.texts(); len(got) != 0 {
		t.Fatalf("the removed device got %v", got)
	}
	if got := stays.texts(); len(got) != 1 || got[0] != "later" {
		t.Fatalf("the device that stays got %v", got)
	}
}
