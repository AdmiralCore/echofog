package chat

import (
	"context"
	"errors"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"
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
type MemberKeys struct{}

var errNotYet = errors.New("chat: letters to members are not built")

// LoadMemberKeys reads the keys from kv, making them the first time.
func LoadMemberKeys(kv store.KV) (*MemberKeys, error) { return &MemberKeys{}, nil }

// Public are the keys to publish: the X25519 sealing key and the ML-KEM-768 encapsulation key.
func (k *MemberKeys) Public() (sealKey, kem []byte) { return nil, nil }

// SealMember puts content, a serialised PersonalMessageProto, into a letter for to.
func SealMember(self MemberSelf, to MemberAddress, content []byte, now time.Time) ([]byte, error) {
	return nil, errNotYet
}

// MemberInbox opens the letters to this node as a member of spaces.
type MemberInbox struct {
	Self    [32]byte
	Keys    *MemberKeys
	Seen    store.KV
	Now     func() time.Time
	Handler MemberHandler
	// Newer is the newest device list held of an account, nil when none.
	Newer func(node [32]byte) *objects.DeviceList
	// Control takes a control message of a letter; nil: none is taken.
	Control func(from [32]byte, c *chatpb.Control)
}

// Take handles a blob of a mailbox queue. mine says it was a letter to a member; ack says it may be
// acknowledged.
func (b *MemberInbox) Take(ctx context.Context, envelope []byte) (mine, ack bool) {
	return false, false
}

// sealMemberBox seals to the keys of to the letter that letter builds for the box.
func sealMemberBox(to MemberAddress, letter func(eph [32]byte, kem []byte) ([]byte, error)) ([]byte, error) {
	return nil, errNotYet
}
