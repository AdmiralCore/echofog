package chat

import (
	"bytes"
	"context"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// introOf is the introduction p would send now.
func introOf(t *testing.T, p *peer, seq uint64) *chatpb.Intro {
	t.Helper()
	now := p.w.clock.Now()
	a := objects.Anchor{Operator: objects.OperatorOurs, Addrs: []*pb.Addr{{Suite: 1, Host: "192.0.2.1", Port: 4430, Mask: 1}}}
	a.Node[0], a.HS[0], a.MaskKey[0] = 7, 8, 9
	var anchors []byte
	err := p.tw.Account.WithSigner(func(s *keys.Signer) (err error) {
		anchors, err = objects.SealAnchors(s, seq, uint64(now.Add(20*24*time.Hour).Unix()), []objects.Anchor{a})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	ref := func(role chatpb.QueueRole, b byte) *chatpb.QueueRef {
		return &chatpb.QueueRef{Anchor: a.Node[:], Queue: bytes.Repeat([]byte{b}, 16), Role: role, NotAfter: uint64(now.Add(24 * time.Hour).Unix())}
	}
	return &chatpb.Intro{Devices: p.dl.Env.Raw, Prekeys: p.prekeys().Env.Raw, Anchors: anchors,
		Private: ref(chatpb.QueueRole_QUEUE_ROLE_PRIVATE, 1), Recovery: ref(chatpb.QueueRole_QUEUE_ROLE_RECOVERY, 2), MeetSecret: bytes.Repeat([]byte{3}, 16)}
}

func nothingOf(t *testing.T, e *kenv, a, b *peer) {
	t.Helper()
	if e.books[a.self.Node].DeviceList(b.self.Node) != nil {
		t.Fatal("the device list got into the book")
	}
	if _, ok := e.dirFor(a.self.Node).Introduced(b.self.Node); ok {
		t.Fatal("the introduction is kept")
	}
}

func TestAnIntroWhoseSignaturesHoldIsKeptAndAnswersTheDirectory(t *testing.T) {
	e := newKenv(t)
	a, b := e.w.newPeer(), e.w.newPeer()
	e.dhtDown, e.direct = true, false
	d := e.dirFor(a.self.Node)
	if err := d.Offer(b.self.Node, introOf(t, b, 5)); err != nil {
		t.Fatal(err)
	}
	res, err := d.Resolve(context.Background(), b.self.Node)
	if err != nil || len(res.Prekeys) != 1 || res.Prekeys[0].DeviceID != b.self.Device {
		t.Fatalf("resolve after the introduction: %v", err)
	}
	d.wait()
	d = e.restart(a.self.Node)
	got, ok := d.Introduced(b.self.Node)
	if !ok || got.Seq != 5 || len(got.Anchors) != 1 || got.Private.GetQueue()[0] != 1 || got.Recovery.GetQueue()[0] != 2 || len(got.Meet) != 16 {
		t.Fatalf("kept over a restart: %v %+v", ok, got)
	}
	// an older address does not replace a newer one
	if err := d.Offer(b.self.Node, introOf(t, b, 4)); err != nil {
		t.Fatalf("a late letter with an older intro: %v", err)
	}
	if got, _ := d.Introduced(b.self.Node); got.Seq != 5 {
		t.Fatalf("seq %d after an older intro", got.Seq)
	}
}

func TestAnIntroWithAForeignSignatureLeavesNothing(t *testing.T) {
	e := newKenv(t)
	a, b, c := e.w.newPeer(), e.w.newPeer(), e.w.newPeer()
	d := e.dirFor(a.self.Node)
	for name, spoil := range map[string]func(in, other *chatpb.Intro){
		"devices": func(in, other *chatpb.Intro) { in.Devices = other.Devices },
		"prekeys": func(in, other *chatpb.Intro) { in.Prekeys = other.Prekeys },
		"anchors": func(in, other *chatpb.Intro) { in.Anchors = other.Anchors },
	} {
		in := introOf(t, b, 1)
		spoil(in, introOf(t, c, 1))
		if err := d.Offer(b.self.Node, in); err == nil {
			t.Fatalf("%s of another account was taken", name)
		}
		nothingOf(t, e, a, b)
	}
}

func TestTheUnverifiedIntroductionsHaveABudget(t *testing.T) {
	e := newKenv(t)
	var contact *peer
	e.protect = func(n [32]byte) bool { return contact != nil && n == contact.self.Node }
	a := e.w.newPeer()
	contact = e.w.newPeer()
	d := e.dirFor(a.self.Node)
	offer := func(p *peer) {
		t.Helper()
		if err := d.Offer(p.self.Node, introOf(t, p, 1)); err != nil {
			t.Fatal(err)
		}
	}
	offer(contact)
	first := e.w.newPeer()
	offer(first)
	var last *peer
	for i := 0; i < maxUnverified; i++ {
		e.w.clock.Add(time.Second)
		last = e.w.newPeer()
		offer(last)
	}
	if _, ok := d.Introduced(first.self.Node); ok {
		t.Fatal("the 201st unverified introduction did not push out the oldest")
	}
	for name, p := range map[string]*peer{"the contact": contact, "the newest": last} {
		if _, ok := d.Introduced(p.self.Node); !ok {
			t.Fatalf("%s is gone", name)
		}
	}
	e.w.clock.Add(unverifiedLife + time.Hour)
	if _, ok := d.Introduced(last.self.Node); ok {
		t.Fatal("an unverified introduction older than 14 days is still served")
	}
	if _, ok := d.Introduced(contact.self.Node); !ok {
		t.Fatal("the contact is gone with age")
	}
}

// A stranger the directory knows nothing of writes first: the letter introduces its sender, and is
// read although no lookup answers.
func TestAFirstLetterWithAnIntroIsReadWithoutADirectory(t *testing.T) {
	e := newKenv(t)
	var b *peer
	var own *chatpb.Intro
	base := e.w.tune
	e.w.tune = func(sc *ServiceConfig) {
		base(sc)
		sc.Intro = func() *chatpb.Intro {
			if b == nil || sc.Self.Node != b.self.Node {
				return nil
			}
			return own
		}
	}
	a := e.w.newPeer()
	b = e.w.newPeer()
	own = introOf(t, b, 1)
	e.know(b, a)
	if !e.dirFor(b.self.Node).keep(a.self.Node, a.prekeys(), a.prekeys().Env.Raw, true) {
		t.Fatal("b does not keep the prekeys of a")
	}
	e.dhtDown, e.direct = true, false
	e.w.mu.Lock()
	e.w.down[a.self.Device] = true
	e.w.mu.Unlock()
	id := e.w.send(b, a, "hello from a stranger")
	e.w.pass(b, 5*time.Second)
	eventually(t, "the letter is in the mailbox", func() bool { return status(b, id) == StateMailbox })
	e.w.mu.Lock()
	envs := e.w.mail[a.self.Node]
	e.w.mu.Unlock()
	if len(envs) == 0 {
		t.Fatal("nothing was deposited")
	}
	if code, _ := a.svc.receive(context.Background(), envs[0], 0); code != chatpb.StatusOK {
		t.Fatalf("the first letter: status %d", code)
	}
	if _, ok := e.dirFor(a.self.Node).Introduced(b.self.Node); !ok {
		t.Fatal("the introduction was not kept")
	}
	if !a.svc.TookIntro(envs[0]) || a.svc.TookIntro(envs[0]) {
		t.Fatal("the letter that came with an introduction is told of once")
	}
	// a letter without one is not
	c, d := e.w.newPeer(), e.w.newPeer()
	e.dhtDown = false
	e.w.mu.Lock()
	e.w.down[d.self.Device] = true
	e.w.mu.Unlock()
	e.w.send(c, d, "plain")
	e.w.pass(c, 5*time.Second)
	e.w.mu.Lock()
	plain := e.w.mail[d.self.Node]
	e.w.mu.Unlock()
	if len(plain) == 0 {
		t.Fatal("nothing was deposited for d")
	}
	{
		if d.svc.receive(context.Background(), plain[0], 0); d.svc.TookIntro(plain[0]) {
			t.Fatal("a letter without an introduction is told of")
		}
	}
}

// A forgotten introduction gives no address, also after a restart of the directory.
func TestAForgottenIntroductionGivesNoAddress(t *testing.T) {
	e := newKenv(t)
	a, b := e.w.newPeer(), e.w.newPeer()
	d := e.dirFor(a.self.Node)
	if err := d.Offer(b.self.Node, introOf(t, b, 5)); err != nil {
		t.Fatal(err)
	}
	(&Service{cfg: ServiceConfig{Dir: d}}).ForgetIntro(b.self.Node)
	if _, ok := d.Introduced(b.self.Node); ok {
		t.Fatal("still introduced")
	}
	d.wait()
	if _, ok := e.restart(a.self.Node).Introduced(b.self.Node); ok {
		t.Fatal("introduced again after a restart")
	}
}

// Each device of an account numbers its anchors by itself: an introduction with older ones than another device gave
// still brings the keys of its device and the signed list, and changes no address.
func TestTheKeysOfADeviceAreTakenThoughItsAnchorsAreOlder(t *testing.T) {
	e := newKenv(t)
	a, b := e.w.newPeer(), e.w.newPeer()
	b2 := e.w.newSibling(b)
	e.dhtDown, e.direct = true, false
	d := e.dirFor(a.self.Node)
	if err := d.Offer(b.self.Node, introOf(t, b, 5)); err != nil {
		t.Fatal(err)
	}
	if err := d.OfferKeys(b.self.Node, introOf(t, b2, 4)); err != nil {
		t.Fatal(err)
	}
	res, err := d.Resolve(WithDevice(context.Background(), b2.self.Device), b.self.Node)
	// the asked device comes first; the others whose keys are held follow
	if err != nil || len(res.Prekeys) == 0 || res.Prekeys[0].DeviceID != b2.self.Device {
		t.Fatalf("the keys of the other device: %v", err)
	}
	if got, _ := d.Introduced(b.self.Node); got.Seq != 5 {
		t.Fatalf("seq %d after an older intro", got.Seq)
	}
	d.wait()
}
