package chat

import (
	"context"
	"errors"
	"time"

	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// Reason is what the service tells a Reporter about a send.
type Reason int

const (
	// ReasonRefused: DELIVERED said refused or no session (the peer lost its state).
	ReasonRefused Reason = iota + 1
	// ReasonKeyMismatch: the handshake with the device failed on its key.
	ReasonKeyMismatch
	// ReasonStarted: a Start (a first message of a session) used the prekeys the directory gave.
	ReasonStarted
)

// Reporter is the optional second half of a Directory: the service reports what a send learned.
type Reporter interface {
	Report(account, device [32]byte, r Reason)
}

// BundleLink is the optional second half of a Link: one BUNDLE_GET to a device.
type BundleLink interface {
	Bundle(ctx context.Context, device [32]byte) ([]byte, error)
}

// ErrKeyMismatch is a handshake with a device that failed because its key is not the one expected.
var ErrKeyMismatch = errors.New("chat: device key mismatch")

// Book is the card book KnownDir reads and feeds; *session.CardBook satisfies it.
type Book interface {
	DeviceList(node [32]byte) *objects.DeviceList
	AddDeviceList(dl *objects.DeviceList) error
	Add(c *objects.Card) (objects.AddResult, error)
	Latest(device [32]byte) *objects.Card
}

// KnownDirConfig configures a KnownDir.
type KnownDirConfig struct {
	DHT  Directory // nil: no DHT
	Book Book
	Link BundleLink // nil: no BUNDLE_GET
	// Live says whether a main session with the device is up.
	Live func(device [32]byte) bool
	// Direct says whether a direct connection may be opened for a send (not anonymous, no proxy, not relay-only,
	// not background-suspended). Nil means no.
	Direct func() bool
	// PrekeysHash returns the prekeys_hash of the newest unexpired card of the device (objects.md §3.1), or nil.
	PrekeysHash func(device [32]byte) []byte
	// Protected says an account is a contact (evicted last); nil: none.
	Protected func(node [32]byte) bool
	// MaxAccounts bounds the kept accounts; zero means 4096.
	MaxAccounts int
	KV          store.KV
	Now         func() time.Time
}

// KnownDir is the directory of chat/2 and files/2: known data first, the device itself next, the DHT last
// (docs/protocol/v2/chat-addressing.md).
type KnownDir struct{ cfg KnownDirConfig }

// NewKnownDir returns a KnownDir.
func NewKnownDir(cfg KnownDirConfig) (*KnownDir, error) { return &KnownDir{cfg: cfg}, nil }

// Resolve implements Directory.
func (d *KnownDir) Resolve(ctx context.Context, account [32]byte) (*dht.Resolved, error) {
	return nil, errors.New("chat: KnownDir is not implemented")
}

// Report implements Reporter.
func (d *KnownDir) Report(account, device [32]byte, r Reason) {}

// Bundle is one BUNDLE_GET to a device over a chat/2 stream: the answer is a prekeys/2 object (not verified here).
func (l *StreamLink) Bundle(ctx context.Context, device [32]byte) ([]byte, error) {
	return nil, errors.New("chat: Bundle is not implemented")
}

type freshKey struct{}

// WithFreshStart marks a lookup made for a new Start: a prekeys object whose one-time prekey was used is not served.
func WithFreshStart(ctx context.Context) context.Context {
	return context.WithValue(ctx, freshKey{}, true)
}
