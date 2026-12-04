package mailbox

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/echofog/echofog-core/internal/v2/objects"
)

// ErrNotImplemented marks a declared function that has no body yet.
var ErrNotImplemented = errors.New("mailbox: not implemented")

// QueueRole says what a queue is for; the values are those of chat/2 QueueRole.
type QueueRole uint8

// Queue roles.
const (
	RoleLink     QueueRole = 1
	RolePrivate  QueueRole = 2
	RoleRecovery QueueRole = 3
	RoleSpace    QueueRole = 4
)

// Bounds of one FETCH_MANY (services.md §5).
const (
	MaxManyQueues = 64
	MaxManyWait   = 30 * time.Second
)

// QueueAuth is what the owner of a queue needs to read it.
type QueueAuth struct {
	Role  QueueRole
	Queue [QueueSize]byte
	// Seed is the Ed25519 seed of the queue's auth key.
	Seed [32]byte
	// After is the last item already handled; nil starts at the oldest.
	After []byte
}

// AnchorSet is the anchors an account receives mail on, as its anchors/1 object lists them.
type AnchorSet struct {
	Seq      uint64
	NotAfter time.Time
	Anchors  []objects.Anchor
}

// Fetcher reads many queues of one anchor with one request.
type Fetcher struct {
	Dial Dialer
	Rand io.Reader
}

// FetchMany reads the queues on the anchor. With nothing to read it waits up to wait for an item in
// any of them. Every item names its queue.
func (f *Fetcher) FetchMany(ctx context.Context, anchor [32]byte, queues []QueueAuth, wait time.Duration) ([]Item, error) {
	return nil, ErrNotImplemented
}

// QueueProof is one queue of a FETCH_MANY: its ID, the cursor in it and the proof of the right to read.
type QueueProof struct {
	Queue []byte
	After []byte
	Auth  []byte
}

// FetchManyFrame is FETCH_MANY (0x49). The answer is ITEMS, each item naming its queue.
type FetchManyFrame struct {
	Req    uint64
	Queues []QueueProof
	Max    uint32
	Wait   uint32
}

// Append encodes the frame body.
func (m FetchManyFrame) Append(b []byte) []byte { return b }

// ParseFetchMany parses a FETCH_MANY body.
func ParseFetchMany(p []byte) (FetchManyFrame, error) { return FetchManyFrame{}, ErrNotImplemented }

// StatusBadPow is what an external sender hears of a missing or insufficient proof of work.
const StatusBadPow = StatusPowRequired

// ExternalStatus is the DEPOSITED status an external sender may see for a mailbox answer.
func ExternalStatus(status uint32) uint32 { return StatusRefused }

// ManyConn is a Conn that can read many queues with one request.
type ManyConn interface {
	Conn
	FetchMany(ctx context.Context, m FetchManyFrame) (Items, error)
}

// FetchMany reads many queues at once, waiting for an item in any of them. A queue the relay does
// not know is skipped.
func (s *Server) FetchMany(ctx context.Context, p Peer, m FetchManyFrame) ([]Item, bool, error) {
	return nil, false, ErrNotImplemented
}
