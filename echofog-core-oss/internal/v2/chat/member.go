package chat

import (
	"context"
	"crypto/cipher"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"
	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/curve25519"
	"golang.org/x/crypto/hkdf"
	"google.golang.org/protobuf/proto"
)

// Letters to the members of a space (services.md 4.2.2): sealed to the keys of the member's records in
// the space log, without a ratchet, and deposited into the member's queue for that space.
const (
	memberSealLabel = "echofog/chat2/member-seal"
	memberKeysKey   = "member:keys"
	memberSeen      = "mlseen:"
	// memberSeenFor is how long a box that was taken is remembered: a letter has no freshness of its
	// own, and a mailbox keeps one for 14 days.
	memberSeenFor = 15 * 24 * time.Hour
	memberKeySize = curve25519.ScalarSize + mlkem.SeedSize
)

var (
	errNoMembers = errors.New("chat: letters to members are not set up")
	errNoQueues  = errors.New("chat: no queue of the member")
)

// MemberAddress is where letters reach a member of a space, by the records of the space log.
type MemberAddress struct {
	Node    [32]byte
	SealKey []byte // X25519, ReachBody.seal_key
	KEM     []byte // ML-KEM-768, MemberKeysBody.kem
	Queues  []MailTarget
}

// DeviceSigner lends the signing key of this device; *identity.Device does.
type DeviceSigner interface {
	WithSigner(func(*keys.Signer) error) error
}

// MemberSelf is what a node signs its letters to members with.
type MemberSelf struct {
	Device DeviceSigner
	// Devices is the devices/2 envelope of the account, naming Device.
	Devices func(now time.Time) ([]byte, error)
}

// MemberHandler is the application's side of letters to members.
type MemberHandler interface {
	// Member says whether the account with this key shares a space with this node.
	Member(pub [32]byte) bool
	// TakeMember takes what a letter of such an account carries; an error asks for it again.
	TakeMember(ctx context.Context, pub [32]byte, m *chatpb.PersonalMessageProto) error
}

// MemberKeys are the private keys letters to this node as a member are sealed to.
type MemberKeys struct {
	x, xPub []byte
	kem     *mlkem.DecapsulationKey768
}

// LoadMemberKeys reads the keys from kv, making them the first time. The store encrypts what it keeps.
func LoadMemberKeys(kv store.KV) (*MemberKeys, error) {
	raw, err := kv.Get([]byte(memberKeysKey))
	if errors.Is(err, store.ErrNotFound) {
		raw = make([]byte, memberKeySize)
		if _, err := io.ReadFull(rand.Reader, raw); err != nil {
			return nil, err
		}
		err = kv.Put([]byte(memberKeysKey), raw)
	}
	if err != nil {
		return nil, err
	}
	if len(raw) != memberKeySize {
		return nil, errors.New("chat: the stored member keys have a wrong length")
	}
	k := &MemberKeys{x: raw[:curve25519.ScalarSize]}
	if k.xPub, err = curve25519.X25519(k.x, curve25519.Basepoint); err != nil {
		return nil, err
	}
	if k.kem, err = mlkem.NewDecapsulationKey768(raw[curve25519.ScalarSize:]); err != nil {
		return nil, err
	}
	return k, nil
}

// Public are the keys to publish: the X25519 sealing key and the ML-KEM-768 encapsulation key.
func (k *MemberKeys) Public() (sealKey, kem []byte) {
	return append([]byte(nil), k.xPub...), k.kem.EncapsulationKey().Bytes()
}

func memberAEAD(shared, kemShared, eph, sealKey, kemText []byte) (cipher.AEAD, error) {
	sum := sha256.Sum256(kemText)
	info := append(append(append([]byte(memberSealLabel), eph...), sealKey...), sum[:]...)
	ikm := append(append([]byte(nil), shared...), kemShared...)
	key := make([]byte, chacha20poly1305.KeySize)
	if _, err := io.ReadFull(hkdf.New(sha256.New, ikm, nil, info), key); err != nil {
		return nil, err
	}
	return chacha20poly1305.New(key)
}

func memberAAD(to, eph, kemText []byte) []byte {
	return append(append(append([]byte(nil), to...), eph...), kemText...)
}

// sealMemberBox seals to the keys of to the letter that letter builds for the box.
func sealMemberBox(to MemberAddress, letter func(eph [32]byte, kem []byte) ([]byte, error)) ([]byte, error) {
	ek, err := mlkem.NewEncapsulationKey768(to.KEM)
	if err != nil {
		return nil, err
	}
	sk := make([]byte, curve25519.ScalarSize)
	if _, err := io.ReadFull(rand.Reader, sk); err != nil {
		return nil, err
	}
	eph, err := curve25519.X25519(sk, curve25519.Basepoint)
	if err != nil {
		return nil, err
	}
	shared, err := curve25519.X25519(sk, to.SealKey) // errors on a short or low-order key
	if err != nil {
		return nil, err
	}
	kemShared, kemText := ek.Encapsulate()
	aead, err := memberAEAD(shared, kemShared, eph, to.SealKey, kemText)
	if err != nil {
		return nil, err
	}
	plain, err := letter([32]byte(eph), kemText)
	if err != nil {
		return nil, err
	}
	box := aead.Seal(nil, make([]byte, chacha20poly1305.NonceSize), plain, memberAAD(to.Node[:], eph, kemText))
	env, err := objects.Marshal(&chatpb.SealedEnvelope{To: to.Node[:], Eph: eph, Box: box, Kem: kemText})
	if err == nil && len(env) > chatpb.MaxEnvelope {
		err = chatpb.ErrTooLarge
	}
	return env, err
}

// SealMember puts content, a serialised PersonalMessageProto, into a letter for to that names the sender's
// device list by hash.
func SealMember(self MemberSelf, to MemberAddress, content []byte, now time.Time) ([]byte, error) {
	return sealMember(self, to, content, now, func(uint64) bool { return false })
}

// SealMemberWithList is SealMember with the list whole: for a member that has not confirmed it.
func SealMemberWithList(self MemberSelf, to MemberAddress, content []byte, now time.Time) ([]byte, error) {
	return sealMember(self, to, content, now, func(uint64) bool { return true })
}

// sealMember puts the list into the letter whole when whole says so for its seq.
func sealMember(self MemberSelf, to MemberAddress, content []byte, now time.Time, whole func(seq uint64) bool) ([]byte, error) {
	devices, err := self.Devices(now)
	if err != nil {
		return nil, err
	}
	list, err := objects.VerifyCarriedDeviceList(devices, now)
	if err != nil {
		return nil, err
	}
	full := whole(list.Env.Seq)
	return sealMemberBox(to, func(eph [32]byte, kemText []byte) (letter []byte, err error) {
		err = self.Device.WithSigner(func(s *keys.Signer) error {
			letter, err = chatpb.SignMemberLetter(s, devices, full, to.Node, eph, kemText, content)
			return err
		})
		return letter, err
	})
}

// MemberInbox opens the letters to this node as a member of spaces.
type MemberInbox struct {
	Self    [32]byte
	Keys    *MemberKeys
	Seen    store.KV
	Now     func() time.Time
	Handler MemberHandler
	// Revoked is ServiceConfig.Revoked.
	Revoked func(account, device [32]byte) bool
	// Newer is the newest device list held of an account, nil when none.
	Newer func(node [32]byte) *objects.DeviceList
	// Control takes a control message of a letter; nil: none is taken.
	Control func(from [32]byte, c *chatpb.Control)

	// Wake says that Due has something; nil: nobody waits.
	Wake func()

	mu        sync.Mutex // one letter at a time: two copies of a box must not both be taken
	waits     map[[32]byte]*listWait
	replies   map[[32]byte]*ListMail
	answered  map[[32]byte]time.Time
	confirmed map[[32]byte]sentConfirm
}

func (b *MemberInbox) open(m *chatpb.SealedEnvelope) ([]byte, error) {
	kemShared, err := b.Keys.kem.Decapsulate(m.GetKem())
	if err != nil {
		return nil, err
	}
	shared, err := curve25519.X25519(b.Keys.x, m.GetEph())
	if err != nil {
		return nil, err
	}
	aead, err := memberAEAD(shared, kemShared, m.GetEph(), b.Keys.xPub, m.GetKem())
	if err != nil {
		return nil, err
	}
	return aead.Open(nil, make([]byte, chacha20poly1305.NonceSize), m.GetBox(), memberAAD(m.GetTo(), m.GetEph(), m.GetKem()))
}

// Take handles a blob of a mailbox queue. mine says it was a letter to a member; ack says it may be
// acknowledged: true once it was taken or never can be.
func (b *MemberInbox) Take(ctx context.Context, envelope []byte) (mine, ack bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.takeLocked(ctx, envelope)
}

func (b *MemberInbox) takeLocked(ctx context.Context, envelope []byte) (mine, ack bool) {
	m, err := chatpb.ParseSealedEnvelope(envelope)
	if err != nil || len(m.GetKem()) == 0 || b.Keys == nil {
		return false, false
	}
	if string(m.GetTo()) != string(b.Self[:]) {
		return true, true
	}
	sum := sha256.Sum256(m.GetBox())
	seen := []byte(memberSeen + hex.EncodeToString(sum[:]))
	had, err := b.Seen.Has(seen)
	if err != nil {
		return true, false
	}
	if had {
		return true, true
	}
	plain, err := b.open(m)
	if err != nil {
		return false, false // not sealed to the keys of a member: a personal letter has a kem too
	}
	var pub [32]byte
	// the list, the device, the signature and the membership; nothing of the content before them
	letter, err := chatpb.OpenMemberLetter(plain, b.Self, [32]byte(m.GetEph()), m.GetKem(), b.Now(), b.heldList, func(dl *objects.DeviceList) bool {
		copy(pub[:], dl.Account.Key())
		return b.Handler.Member(pub)
	})
	if missing := (*chatpb.MissingList)(nil); errors.As(err, &missing) {
		return true, b.await(ctx, envelope, missing)
	}
	if err != nil {
		return true, true
	}
	node := letter.Devices.NodeID
	if b.Newer != nil {
		if n := b.Newer(node); n != nil && n.Newer(letter.Devices) && !n.Contains(letter.Device) {
			return true, true
		}
	}
	if b.Revoked != nil && b.Revoked(node, letter.Device.ID()) {
		return true, true
	}
	pm, err := chatpb.ParsePersonal(letter.Content)
	if err != nil || !spaceMail(pm) {
		return true, true
	}
	if c := pm.GetControl(); c.GetDevices() != nil {
		if len(c.GetDevices().GetWant()) > 0 {
			b.askedFor(node, pub)
		} else if seq := c.GetDevices().GetHas(); seq > 0 {
			b.holds(node, seq)
		}
	} else if c != nil {
		if b.Control != nil {
			b.Control(node, c)
		}
	} else if err := b.Handler.TakeMember(withLetterStored(ctx, envelope), pub, pm); err != nil {
		return true, false
	}
	// should this not be written, the letter may be taken again, which the log makes harmless
	_ = b.Seen.PutTTL(seen, []byte{1}, memberSeenFor)
	if letter.List != nil {
		b.confirm(node, pub, letter.Devices.Env.Seq)
		b.gotList(node, letter.List)
	}
	return true, true
}

type letterStoredKey struct{}

func withLetterStored(ctx context.Context, envelope []byte) context.Context {
	if at, ok := mailbox.StoredAt(ctx, envelope); ok {
		return context.WithValue(ctx, letterStoredKey{}, at)
	}
	return ctx
}

// LetterStored is when the anchor stored the letter of a member that is being taken with ctx.
func LetterStored(ctx context.Context) (time.Time, bool) {
	at, ok := ctx.Value(letterStoredKey{}).(time.Time)
	return at, ok
}

// roomAnnouncement says whether metadata is an announcement of a voice room: a call that is under way ("call",
// "alive") or somebody who enters its channel ("enter"). The keys are read exactly as written.
func roomAnnouncement(md string) bool {
	body, ok := strings.CutPrefix(md, "fogcall2:")
	if !ok || len(body) > maxRoomAnnouncement {
		return false
	}
	var w map[string]json.RawMessage
	var k, r string
	if json.Unmarshal([]byte(body), &w) != nil || json.Unmarshal(w["k"], &k) != nil || json.Unmarshal(w["r"], &r) != nil {
		return false
	}
	return r != "" && (k == "call" || k == "alive" || k == "enter")
}

const maxRoomAnnouncement = 1 << 10

// spaceMail says whether a message is one of those a letter to a member carries: an event of a log, a
// message of a comparison, a request for an address or an announcement of a voice room, alone. A member of a space is no contact.
func spaceMail(m *chatpb.PersonalMessageProto) bool {
	parts := 0
	if len(m.GetConvEvent()) > 0 {
		parts++
	}
	if len(m.GetConvSync()) > 0 {
		parts++
	}
	if c := m.GetControl(); c != nil {
		if c.GetAddressRequest() == nil && c.GetDevices() == nil {
			return false
		}
		parts++
	}
	room := roomAnnouncement(m.GetMetadata())
	if room {
		parts++
	}
	rest := proto.Clone(m).(*chatpb.PersonalMessageProto)
	rest.Id, rest.Pad, rest.ConvEvent, rest.ConvSync, rest.Control = "", nil, nil, nil, nil
	if room {
		rest.Metadata, rest.Timestamp = "", 0
	}
	return parts == 1 && proto.Size(rest) == 0
}

// ---- the service --------------------------------------------------------------------------------------

type memberSide struct {
	self  MemberSelf
	inbox *MemberInbox
}

func (s *Service) loadMemberKeys() (*MemberKeys, error) {
	s.memberKeys.Lock()
	defer s.memberKeys.Unlock()
	return LoadMemberKeys(s.cfg.Store)
}

// MemberPublic are the keys of this node to publish in the records of its spaces (ReachBody.seal_key,
// MemberKeysBody.kem).
func (s *Service) MemberPublic() (sealKey, kem []byte, err error) {
	k, err := s.loadMemberKeys()
	if err != nil {
		return nil, nil, err
	}
	sealKey, kem = k.Public()
	return sealKey, kem, nil
}

// SetMembers starts the letters to and from the members of spaces. A handler that is also a Reacher is
// asked for a newer address of an account when the service has no other Reacher.
func (s *Service) SetMembers(self MemberSelf, h MemberHandler) error {
	k, err := s.loadMemberKeys()
	if err != nil {
		return err
	}
	s.members.Store(&memberSide{self: self, inbox: &MemberInbox{
		Self: s.cfg.Self.Node, Keys: k, Seen: s.cfg.Store, Now: s.cfg.Now, Handler: h, Wake: s.notify,
		Revoked: s.cfg.Revoked,
		Newer: func(node [32]byte) *objects.DeviceList {
			if res, _, ok := s.cachedResolve(node); ok && res != nil {
				return res.Devices
			}
			return nil
		},
		Control: func(from [32]byte, c *chatpb.Control) {
			// the address is for contacts alone
			if !s.Contact(from) {
				return
			}
			if c.GetAddressRequest() != nil {
				s.answerAddressRequest(from) // as for a request that came in a session (dispatch)
			}
			if f := s.cfg.Events.Control; f != nil {
				f(from, c)
			}
		},
	}})
	return nil
}

// reacher is who looks for a newer address in the shared spaces; nil: nobody.
func (s *Service) reacher() Reacher {
	if s.cfg.Reach != nil {
		return s.cfg.Reach
	}
	if m := s.members.Load(); m != nil {
		if r, ok := m.inbox.Handler.(Reacher); ok {
			return r
		}
	}
	return nil
}

// takeMember handles an item of a mailbox queue that is a letter to a member.
func (s *Service) takeMember(ctx context.Context, envelope []byte) (mine, ack bool) {
	if m := s.members.Load(); m != nil {
		return m.inbox.Take(ctx, envelope)
	}
	return false, false
}

// SendMember deposits a letter into the queue of a member, on the first of its anchors that takes it.
// There is no outbox and no receipt: what does not arrive the next comparison brings.
func (s *Service) SendMember(ctx context.Context, to MemberAddress, m *chatpb.PersonalMessageProto) error {
	side := s.members.Load()
	qm, ok := s.cfg.Mail.(QueueMail)
	if side == nil || !ok {
		return errNoMembers
	}
	content, err := memberPlain(m)
	if err != nil {
		return err
	}
	env, err := sealMember(side.self, to, content, s.cfg.Now(), side.inbox.unconfirmed(to.Node))
	if err != nil {
		return err
	}
	err = errNoQueues
	for _, t := range live(to.Queues, s.cfg.Now()) {
		if err = qm.DepositTo(ctx, t, env); err == nil {
			return nil
		}
	}
	return err
}

// memberPlain is the content of a letter that carries m: with an ID of its own, padded to its bucket, or to
// the limit of a letter's content where the bucket is above it.
func memberPlain(m *chatpb.PersonalMessageProto) ([]byte, error) {
	c := proto.Clone(m).(*chatpb.PersonalMessageProto)
	var id [chatpb.MessageID]byte
	if _, err := io.ReadFull(rand.Reader, id[:]); err != nil {
		return nil, err
	}
	c.Id, c.Pad = hex.EncodeToString(id[:]), nil
	return chatpb.PadContent(c)
}
