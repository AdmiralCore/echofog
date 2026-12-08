package chat

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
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

func (p *memberPair) flood(t *testing.T, tw *identity.Throwaway, from, n int) (acked, asked int) {
	t.Helper()
	for i := from; i < from+n; i++ {
		p.otherList(t, tw, uint64(i+2))
		if _, ack := p.inbox.Take(context.Background(), p.letter(t, page())); ack {
			acked++
		}
		asked += len(p.inbox.Due(p.now))
		p.now = p.now.Add(time.Second)
	}
	return acked, asked
}

func (p *memberPair) held() (n int) {
	for _, w := range p.inbox.waits {
		n += len(w.letters)
	}
	return n
}

// forged is a letter that names account and a list nobody holds, signed by a key of its maker.
func (p *memberPair) forged(t *testing.T, account keys.AKey, maker *identity.Throwaway, seq uint64) []byte {
	t.Helper()
	env, err := sealMemberBox(p.to, func(eph [32]byte, kem []byte) ([]byte, error) {
		l := &chatpb.MemberLetter{Account: account, Content: memberContent(t, page()), DevicesHash: make([]byte, 32), DevicesSeq: seq}
		_, _ = rand.Read(l.DevicesHash)
		err := maker.Device.WithSigner(func(k *keys.Signer) error {
			l.Device = k.Public()
			sum := sha256.Sum256(kem)
			b := append([]byte(chatpb.MemberLetterLabel), account...)
			b = append(append(append(b, l.Device...), p.to.Node[:]...), eph[:]...)
			l.Sig = k.Sign(append(append(b, sum[:]...), l.Content...))
			return nil
		})
		if err != nil {
			return nil, err
		}
		return objects.Marshal(l)
	})
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func throwaway(t *testing.T) *identity.Throwaway {
	t.Helper()
	tw, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tw.Destroy)
	return tw
}

func TestLettersOfUnknownListsAreNeverAcknowledgedAndHeldWithinLimits(t *testing.T) {
	p := newMemberPair(t)
	for sender := range 18 {
		acked, asked := p.flood(t, throwaway(t), 100*sender, 5)
		if acked != 0 {
			t.Errorf("sender %d: %d letters acknowledged", sender, acked)
		}
		if asked > 3 {
			t.Errorf("sender %d: asked %d times", sender, asked)
		}
		if want := min(2*(sender+1), 32); p.held() != want {
			t.Errorf("sender %d: %d letters held, want %d", sender, p.held(), want)
		}
	}
}

// Forged letters under a member's name take the places; the member's own letter is not lost for that.
func TestForgedLettersDoNotCostARealOne(t *testing.T) {
	p := newStrangePair(t)
	account := keys.New(keys.Ed25519, p.pub[:])
	var forged [][]byte
	makers := make([]*identity.Throwaway, 6)
	for i := range makers {
		makers[i] = throwaway(t)
	}
	for i := range 50 {
		forged = append(forged, p.forged(t, account, makers[i%len(makers)], 1))
		if _, ack := p.inbox.Take(context.Background(), forged[i]); ack {
			t.Fatalf("forged letter %d acknowledged", i)
		}
	}
	if p.held() != 8 {
		t.Fatalf("%d letters held under one account, want 8", p.held())
	}
	env := p.letter(t, page())
	if _, ack := p.inbox.Take(context.Background(), env); ack || len(p.sink.got) != 0 {
		t.Fatalf("the real letter: ack %v, handed over %d", ack, len(p.sink.got))
	}
	if len(p.inbox.Due(p.now)) != 1 {
		t.Fatal("the list was not asked for")
	}
	answer := p.listLetter(t, nil)
	p.inbox.Take(context.Background(), answer)
	if _, ack := p.inbox.Take(context.Background(), env); !ack || len(p.sink.got) != 1 {
		t.Fatalf("the real letter with the list: ack %v, handed over %d", ack, len(p.sink.got))
	}
	// with the list the forged ones are of no device of the account: the anchor drops them
	for i, env := range forged {
		if _, ack := p.inbox.Take(context.Background(), env); !ack {
			t.Fatalf("forged letter %d stays", i)
		}
	}
	if len(p.sink.got) != 1 || p.held() != 0 || len(p.inbox.Due(p.now.Add(time.Hour))) > 1 {
		t.Fatalf("handed over %d, held %d", len(p.sink.got), p.held())
	}
	// one that speaks of a newer list may be of a new device: it stays, and what it makes us ask stays little
	newer := p.forged(t, account, makers[0], 2)
	asked := 0
	for i := range 60 {
		p.now = p.now.Add(time.Minute)
		if _, ack := p.inbox.Take(context.Background(), newer); ack {
			t.Fatalf("a letter of a newer list dropped after %d min", i)
		}
		for _, d := range p.inbox.Due(p.now) {
			if len(d.Want) > 0 {
				asked++
			}
		}
		p.inbox.Take(context.Background(), p.listLetter(t, nil))
	}
	if asked > 3 {
		t.Errorf("asked %d times in an hour", asked)
	}
	// a list of the number it speaks of, without its key, settles it
	list, err := p.tw.DeviceList(2, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	p.self.Devices = func(time.Time) ([]byte, error) { return list, nil }
	p.inbox.Take(context.Background(), p.listLetter(t, nil))
	if _, ack := p.inbox.Take(context.Background(), newer); !ack {
		t.Error("with a list of that number the forged letter stays")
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
