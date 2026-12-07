package chat

import (
	"context"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"google.golang.org/protobuf/proto"
)

// A letter of a list nobody holds costs whoever sends it nothing: what it may cost the receiver is bounded
// (services.md 4.2.2).

// otherList makes the next letters of the pair name a list nobody has seen.
func (p *memberPair) otherList(t *testing.T, tw *identity.Throwaway, seq uint64) {
	t.Helper()
	list, err := tw.DeviceList(seq, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	p.self = MemberSelf{Device: tw.Device, Devices: func(time.Time) ([]byte, error) { return list, nil }}
	copy(p.pub[:], tw.Account.Public().Key())
}

func (p *memberPair) flood(t *testing.T, tw *identity.Throwaway, from, n int) (kept, asked int) {
	t.Helper()
	for i := from; i < from+n; i++ {
		p.otherList(t, tw, uint64(i+2))
		if _, ack := p.inbox.Take(context.Background(), p.letter(t, page())); !ack {
			kept++
		}
		asked += len(p.inbox.Due(p.now))
		p.now = p.now.Add(time.Second)
	}
	return kept, asked
}

func TestLettersOfUnknownListsAreHeldAndAskedForWithinLimits(t *testing.T) {
	p := newMemberPair(t)
	all := 0
	for sender := range 6 {
		tw, err := identity.NewThrowaway()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(tw.Destroy)
		kept, asked := p.flood(t, tw, 100*sender, 20)
		want := 8
		if sender >= 4 {
			want = 0 // 32 in all
		}
		if kept != want {
			t.Errorf("sender %d: %d letters left on the anchor, want %d", sender, kept, want)
		}
		if asked > 3 {
			t.Errorf("sender %d: asked %d times", sender, asked)
		}
		all += kept
	}
	if all != 32 {
		t.Errorf("%d letters left in all", all)
	}
}

func TestAnUnsignedLetterOfAnUnknownListIsNotKept(t *testing.T) {
	p := newStrangePair(t)
	list, err := p.self.Devices(p.now)
	if err != nil {
		t.Fatal(err)
	}
	forged, err := sealMemberBox(p.to, func(eph [32]byte, kem []byte) ([]byte, error) {
		var raw []byte
		if err := p.self.Device.WithSigner(func(k *keys.Signer) (err error) {
			raw, err = chatpb.SignMemberLetter(k, list, false, p.to.Node, eph, kem, memberContent(t, page()))
			return err
		}); err != nil {
			return nil, err
		}
		l := &chatpb.MemberLetter{}
		if err := proto.Unmarshal(raw, l); err != nil {
			return nil, err
		}
		l.Sig = nil
		return objects.Marshal(l)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ack := p.inbox.Take(context.Background(), forged); !ack || len(p.inbox.Due(p.now)) != 0 {
		t.Errorf("an unsigned letter: ack %v", ack)
	}
}

// a mail whose anchor never answers; asked says that a deposit reached it
type silentMail struct{ asked, stop chan struct{} }

func (silentMail) Deposit(context.Context, [32]byte, []byte) error { return nil }

func (m silentMail) DepositTo(context.Context, MailTarget, []byte) error {
	select {
	case m.asked <- struct{}{}:
	default:
	}
	<-m.stop
	return nil
}

type addressedSink struct {
	memberSink
	to MemberAddress
}

func (s *addressedSink) MemberAddressOf([32]byte) (MemberAddress, bool) { return s.to, true }

func TestDispatchDoesNotWaitForALetterAboutLists(t *testing.T) {
	p := newMemberPair(t)
	mail := silentMail{make(chan struct{}, 1), make(chan struct{})}
	w := newWorld(t)
	w.clock.t = time.Now() // the list of the pair is signed against the real clock
	w.tune = func(sc *ServiceConfig) { sc.Mail = mail }
	a := w.newPeer()
	sink := &addressedSink{memberSink: memberSink{member: true}, to: p.to}
	sink.to.Queues = []MailTarget{queue(1)}
	if err := a.svc.SetMembers(p.self, sink); err != nil {
		t.Fatal(err)
	}
	inbox := a.svc.members.Load().inbox
	inbox.mu.Lock()
	inbox.reply(p.to.Node, p.pub).Answer = true
	inbox.mu.Unlock()
	done := make(chan struct{})
	go func() { a.svc.Dispatch(context.Background()); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("Dispatch waits for the anchor")
	}
	select {
	case <-mail.asked:
	case <-time.After(5 * time.Second):
		t.Error("the letter about lists never reached the anchor")
	}
	close(mail.stop)
	<-done
	a.svc.Wait()
}
