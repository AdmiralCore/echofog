package chat

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// What SetMembers hands to the inbox from the service.

// memberOfService is a service that takes letters to members, and a sender whose list it holds and whose
// letters are sealed to it.
func memberOfService(t *testing.T, tune func(p *memberPair, sc *ServiceConfig)) (*memberPair, *peer, *memberSink) {
	t.Helper()
	p := newMemberPair(t)
	w := newWorld(t)
	w.clock.t = time.Now() // the list of the pair is signed against the real clock
	w.tune = func(sc *ServiceConfig) { tune(p, sc) }
	a := w.newPeer()
	sink := &memberSink{member: true}
	if err := a.svc.SetMembers(p.self, sink); err != nil {
		t.Fatal(err)
	}
	inbox := a.svc.members.Load().inbox
	p.to.Node = inbox.Self
	p.to.SealKey, p.to.KEM = inbox.Keys.Public()
	list, err := p.self.Devices(p.now)
	if err != nil {
		t.Fatal(err)
	}
	inbox.mu.Lock()
	defer inbox.mu.Unlock()
	inbox.gotList(keys.New(keys.Ed25519, p.pub[:]).ID(), list)
	return p, a, sink
}

func TestSetMembersRefusesALetterOfARemovedDevice(t *testing.T) {
	removed := false
	p, a, sink := memberOfService(t, func(p *memberPair, sc *ServiceConfig) {
		node, device := keys.New(keys.Ed25519, p.pub[:]).ID(), p.tw.Device.Public().ID()
		sc.Revoked = func(account, d [32]byte) bool { return removed && account == node && d == device }
	})
	if mine, ack := a.svc.takeMember(context.Background(), p.letter(t, page())); !mine || !ack || len(sink.got) != 1 {
		t.Fatalf("before the removal: mine %v ack %v, handed over %d", mine, ack, len(sink.got))
	}
	removed = true
	if mine, ack := a.svc.takeMember(context.Background(), p.letter(t, page())); !mine || !ack || len(sink.got) != 1 {
		t.Errorf("after the removal: mine %v ack %v, handed over %d", mine, ack, len(sink.got))
	}
}

func TestARequestForTheListWakesTheDispatcher(t *testing.T) {
	p, a, _ := memberOfService(t, func(*memberPair, *ServiceConfig) {})
	for len(a.svc.Woken()) > 0 {
		<-a.svc.Woken()
	}
	a.svc.takeMember(context.Background(), p.listLetter(t, make([]byte, 32)))
	select {
	case <-a.svc.Woken():
	default:
		t.Error("the answer waits for the next tick")
	}
}

// Only the primary device renews a list it signed, so a letter with such a list is taken past its term.
func TestAMemberLetterWithAListADeviceSignedOutlivesItsTerm(t *testing.T) {
	p := newMemberPair(t)
	draft, err := p.tw.DeviceList(2, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	list, err := p.tw.Account.SignDeviceList(draft, nil, p.tw.Device)
	if err != nil {
		t.Fatal(err)
	}
	p.self.Devices = func(time.Time) ([]byte, error) { return list, nil }
	env := p.listLetter(t, make([]byte, 32))
	p.now = p.now.Add(identity.DeviceListLifetime + 24*time.Hour)
	if _, err := objects.VerifyDeviceList(list, p.now); err == nil {
		t.Fatal("the list has not expired by then")
	}
	// taken: its request for our list is answered
	p.inbox.Take(context.Background(), env)
	if out := p.inbox.Due(p.now); len(out) != 1 || !out[0].Answer {
		t.Errorf("answers: %+v", out)
	}
}
