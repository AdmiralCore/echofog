package chat

import (
	"context"
	"crypto/rand"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/awnumar/memguard"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/secret"
	"github.com/echofog/echofog-core/internal/v2/store"
	"google.golang.org/protobuf/proto"
)

type memberSink struct {
	member bool
	fail   bool
	got    []*chatpb.PersonalMessageProto
	from   [][32]byte
}

func (s *memberSink) Member([32]byte) bool { return s.member }

func (s *memberSink) TakeMember(_ context.Context, pub [32]byte, m *chatpb.PersonalMessageProto) error {
	if s.fail {
		return errors.New("the disk is full")
	}
	s.got, s.from = append(s.got, m), append(s.from, pub)
	return nil
}

type memberPair struct {
	tw    *identity.Throwaway // the sender
	now   time.Time
	self  MemberSelf
	pub   [32]byte
	to    MemberAddress
	sink  *memberSink
	inbox *MemberInbox
}

func newMemberPair(t *testing.T) *memberPair {
	t.Helper()
	t.Cleanup(memguard.Purge)
	p := &memberPair{now: time.Now(), sink: &memberSink{member: true}}
	tw, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tw.Destroy)
	copy(p.pub[:], tw.Account.Public().Key())
	p.tw = tw
	p.self = MemberSelf{Device: tw.Device,
		// a letter is signed against the real clock, whatever the clock of the test says
		Devices: func(time.Time) ([]byte, error) { return tw.DeviceList(1, time.Now()) }}
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	sk := secret.New(k)
	st, err := store.Open(store.Options{Dir: filepath.Join(t.TempDir(), "v2"), Key: sk})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close(); sk.Destroy() })
	mk, err := LoadMemberKeys(st.Store("v2/chat/member"))
	if err != nil {
		t.Fatal(err)
	}
	again, err := LoadMemberKeys(st.Store("v2/chat/member"))
	if err != nil {
		t.Fatal(err)
	}
	seal, kem := mk.Public()
	if s2, k2 := again.Public(); string(s2) != string(seal) || string(k2) != string(kem) {
		t.Error("the keys are not the same after a restart")
	}
	p.to = MemberAddress{Node: [32]byte{7}, SealKey: seal, KEM: kem}
	p.inbox = &MemberInbox{Self: p.to.Node, Keys: mk, Seen: st.Store("v2/chat/member-seen"), Now: func() time.Time { return p.now }, Handler: p.sink}
	p.knows(t)
	return p
}

func memberContent(t *testing.T, m *chatpb.PersonalMessageProto) []byte {
	t.Helper()
	m.Id = "000102030405060708090a0b0c0d0e0f"
	b, err := objects.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (p *memberPair) letter(t *testing.T, m *chatpb.PersonalMessageProto) []byte {
	t.Helper()
	env, err := SealMember(p.self, p.to, memberContent(t, m), p.now)
	if err != nil {
		t.Fatal(err)
	}
	return env
}

// knows gives the inbox the list of the sender, as a request for it and its answer would.
func (p *memberPair) knows(t *testing.T) {
	t.Helper()
	list, err := p.self.Devices(p.now)
	if err != nil {
		t.Fatal(err)
	}
	var account [32]byte = p.pub
	p.inbox.mu.Lock()
	defer p.inbox.mu.Unlock()
	p.inbox.gotList(keys.New(keys.Ed25519, account[:]).ID(), list)
	p.self.Devices = func(time.Time) ([]byte, error) { return list, nil }
}

func TestAMemberLetterIsTakenOnce(t *testing.T) {
	p := newMemberPair(t)
	env := p.letter(t, &chatpb.PersonalMessageProto{ConvSync: []byte("page")})
	p.sink.fail = true
	if mine, ack := p.inbox.Take(context.Background(), env); !mine || ack {
		t.Fatalf("a letter that could not be taken: mine %v ack %v", mine, ack)
	}
	p.sink.fail = false
	if mine, ack := p.inbox.Take(context.Background(), env); !mine || !ack {
		t.Fatalf("the letter: mine %v ack %v", mine, ack)
	}
	if len(p.sink.got) != 1 || string(p.sink.got[0].GetConvSync()) != "page" || p.sink.from[0] != p.pub {
		t.Fatalf("handed over: %d", len(p.sink.got))
	}
	p.now = p.now.Add(13 * 24 * time.Hour)
	if mine, ack := p.inbox.Take(context.Background(), env); !mine || !ack || len(p.sink.got) != 1 {
		t.Errorf("the same box again: mine %v ack %v, handed over %d times", mine, ack, len(p.sink.got))
	}
}

func TestALetterWithAnotherSignatureIsRefused(t *testing.T) {
	p := newMemberPair(t)
	content := memberContent(t, &chatpb.PersonalMessageProto{ConvSync: []byte("page")})
	env, err := sealMemberBox(p.to, func(eph [32]byte, kem []byte) ([]byte, error) {
		devices, err := p.self.Devices(p.now)
		if err != nil {
			return nil, err
		}
		var raw []byte
		err = p.self.Device.WithSigner(func(s *keys.Signer) error {
			var err error
			raw, err = chatpb.SignMemberLetter(s, devices, true, p.to.Node, eph, kem, content)
			return err
		})
		if err != nil {
			return nil, err
		}
		var l chatpb.MemberLetter
		if err := proto.Unmarshal(raw, &l); err != nil {
			return nil, err
		}
		l.Sig[0] ^= 1
		return objects.Marshal(&l)
	})
	if err != nil {
		t.Fatal(err)
	}
	if mine, ack := p.inbox.Take(context.Background(), env); !mine || !ack || len(p.sink.got) != 0 {
		t.Errorf("mine %v ack %v, handed over %d", mine, ack, len(p.sink.got))
	}
}

func TestALetterOfAStrangerIsRefused(t *testing.T) {
	p := newMemberPair(t)
	p.sink.member = false
	env := p.letter(t, &chatpb.PersonalMessageProto{ConvSync: []byte("page")})
	if mine, ack := p.inbox.Take(context.Background(), env); !mine || !ack || len(p.sink.got) != 0 {
		t.Errorf("mine %v ack %v, handed over %d", mine, ack, len(p.sink.got))
	}
}

func TestALetterCarriesOnlyWhatSpaceMailCarries(t *testing.T) {
	p := newMemberPair(t)
	env := p.letter(t, &chatpb.PersonalMessageProto{Metadata: "hello from a stranger"})
	if mine, ack := p.inbox.Take(context.Background(), env); !mine || !ack || len(p.sink.got) != 0 {
		t.Errorf("a text in a member letter: mine %v ack %v, handed over %d", mine, ack, len(p.sink.got))
	}
	good := p.letter(t, &chatpb.PersonalMessageProto{ConvEvent: []byte("event")})
	if mine, ack := p.inbox.Take(context.Background(), good); !mine || !ack || len(p.sink.got) != 1 {
		t.Errorf("an event: mine %v ack %v, handed over %d", mine, ack, len(p.sink.got))
	}
}

// A letter that does not open with the keys of a member is somebody else's to handle: a personal
// letter carries a KEM ciphertext too.
func TestALetterThatIsNotToAMemberIsLeft(t *testing.T) {
	p := newMemberPair(t)
	env := p.letter(t, &chatpb.PersonalMessageProto{ConvSync: []byte("page")})
	m, err := chatpb.ParseSealedEnvelope(env)
	if err != nil {
		t.Fatal(err)
	}
	m.Box[0] ^= 1
	other, err := objects.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if mine, _ := p.inbox.Take(context.Background(), other); mine {
		t.Fatal("a box that does not open with the member keys was taken as a member letter")
	}
}
