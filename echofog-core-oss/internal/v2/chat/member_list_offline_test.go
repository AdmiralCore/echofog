package chat

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"path/filepath"
	"testing"
	"time"

	"github.com/awnumar/memguard"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/secret"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// Two members who are never online together: every letter lies on an anchor until its reader comes.

type shelf struct{ box map[byte][][]byte }

func (shelf) Deposit(context.Context, [32]byte, []byte) error { return nil }

func (s shelf) DepositTo(_ context.Context, t MailTarget, env []byte) error {
	s.box[t.Queue[0]] = append(s.box[t.Queue[0]], env)
	return nil
}

type party struct {
	*memberSink
	n     byte
	pub   [32]byte
	addr  MemberAddress
	svc   *Service
	other *party
}

func (p *party) MemberAddressOf([32]byte) (MemberAddress, bool) { return p.other.addr, true }

// online takes what lies in the party's queue, keeping what is not acknowledged, and sends what is due.
func (p *party) online(t *testing.T, s shelf) {
	t.Helper()
	items := s.box[p.n]
	s.box[p.n] = nil
	for _, env := range items {
		if _, ack := p.svc.members.Load().inbox.Take(context.Background(), env); !ack {
			s.box[p.n] = append(s.box[p.n], env)
		}
	}
	p.svc.sendListMail(context.Background())
}

func (p *party) say(t *testing.T, text string) {
	t.Helper()
	if err := p.svc.SendMember(context.Background(), p.other.addr, &chatpb.PersonalMessageProto{ConvSync: []byte(text)}); err != nil {
		t.Fatal(err)
	}
}

func twoParties(t *testing.T, now *time.Time) (a, b *party, s shelf) {
	t.Helper()
	t.Cleanup(memguard.Purge)
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	sk := secret.New(k)
	st, err := store.Open(store.Options{Dir: filepath.Join(t.TempDir(), "v2"), Key: sk})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close(); sk.Destroy() })
	s = shelf{box: map[byte][][]byte{}}
	clock := func() time.Time { return *now }
	make1 := func(n byte, name string) *party {
		tw, err := identity.NewThrowaway()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(tw.Destroy)
		list, err := tw.DeviceList(1, *now)
		if err != nil {
			t.Fatal(err)
		}
		p := &party{memberSink: &memberSink{member: true}, n: n}
		copy(p.pub[:], tw.Account.Public().Key())
		node := tw.Account.Public().ID()
		mk, err := LoadMemberKeys(st.Store("v2/chat/member-" + name))
		if err != nil {
			t.Fatal(err)
		}
		seal, kem := mk.Public()
		p.addr = MemberAddress{Node: node, SealKey: seal, KEM: kem, Queues: []MailTarget{{Relay: [32]byte{n}, Queue: [16]byte{n}, NotAfter: now.Add(240 * time.Hour)}}}
		p.svc = &Service{cfg: ServiceConfig{Mail: s, Now: clock}}
		p.svc.members.Store(&memberSide{
			self:  MemberSelf{Device: tw.Device, Devices: func(time.Time) ([]byte, error) { return list, nil }},
			inbox: &MemberInbox{Self: node, Keys: mk, Seen: st.Store("v2/chat/seen-" + name), Now: clock, Handler: p},
		})
		return p
	}
	a, b = make1(1, "a"), make1(2, "b")
	a.other, b.other = b, a
	return a, b, s
}

func (p *party) sendsList() bool { return p.svc.members.Load().inbox.unconfirmed(p.other.addr.Node)(1) }

func TestMembersNeverOnlineTogetherGetEachOthersLetters(t *testing.T) {
	now := time.Now()
	a, b, s := twoParties(t, &now)
	a.say(t, "one")
	a.say(t, "two") // not confirmed yet: this one carries the list too
	b.online(t, s)
	if len(b.got) != 2 {
		t.Fatalf("b took %d letters", len(b.got))
	}
	a.online(t, s)
	b.online(t, s)
	if a.sendsList() || b.sendsList() {
		t.Fatalf("confirmed: a sends its list %v, b %v", a.sendsList(), b.sendsList())
	}
	if len(s.box[1])+len(s.box[2]) != 0 {
		t.Errorf("confirmations go on: %d and %d letters", len(s.box[1]), len(s.box[2]))
	}
	a.say(t, "three")
	b.online(t, s)
	if len(b.got) != 3 {
		t.Errorf("a letter that names the list by hash: b has %d", len(b.got))
	}
}

// A member that confirmed a list and lost it gets the letter all the same, whenever the two come online.
func TestALetterOfALostListIsTakenOnceTheAnswerComes(t *testing.T) {
	now := time.Now()
	a, b, s := twoParties(t, &now)
	a.say(t, "one")
	b.online(t, s)
	a.online(t, s)
	b.online(t, s)
	list, _ := a.svc.members.Load().self.Devices(now)
	sum := sha256.Sum256(list)
	if err := b.svc.members.Load().inbox.Seen.Delete([]byte(memberListKey + listID(a.addr.Node, sum[:]))); err != nil {
		t.Fatal(err)
	}
	a.say(t, "two")
	b.online(t, s) // asks
	now = now.Add(3 * time.Hour)
	b.online(t, s) // gives up waiting here; the letter stays on the anchor
	if len(b.got) != 1 || len(s.box[2]) != 1 {
		t.Fatalf("b has %d letters, %d lie on the anchor", len(b.got), len(s.box[2]))
	}
	now = now.Add(3 * time.Hour)
	a.online(t, s) // answers
	if !a.sendsList() {
		t.Error("after a request the confirmation still counts")
	}
	now = now.Add(3 * time.Hour)
	b.online(t, s)
	b.online(t, s) // what was not acknowledged is offered again
	if len(b.got) != 2 || string(b.got[1].GetConvSync()) != "two" {
		t.Fatalf("b has %d letters", len(b.got))
	}
}
