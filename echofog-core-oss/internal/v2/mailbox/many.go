package mailbox

import (
	"context"
	"errors"
	"io"
	"math"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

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
// any of them. Every item names its queue; the answer lists the queues the relay does not know.
func (f *Fetcher) FetchMany(ctx context.Context, anchor [32]byte, queues []QueueAuth, wait time.Duration) (Items, error) {
	return Items{}, ErrNotImplemented
}

// QueueProof is one queue of a FETCH_MANY: its ID, the cursor in it and the proof of the right to read.
type QueueProof struct {
	Queue []byte
	After []byte
	// Auth is the FETCH proof of the queue (operation OpFetch) over the request number of the frame.
	Auth []byte
}

// FetchManyFrame is FETCH_MANY (0x49). The answer is ITEMS, each item naming its queue.
type FetchManyFrame struct {
	Req    uint64
	Queues []QueueProof
	Max    uint32
	Wait   uint32 // seconds, at most MaxManyWait
}

// maxAuth bounds the proof of a queue, as in FETCH.
const maxAuth = 128

// Append encodes the frame body.
func (m FetchManyFrame) Append(b []byte) []byte {
	b = pbUint(b, 1, m.Req)
	for _, q := range m.Queues {
		body := pbBytes(nil, 1, q.Queue)
		body = pbBytes(body, 2, q.After)
		body = pbBytes(body, 3, q.Auth)
		b = pbBytes(b, 2, body)
	}
	b = pbUint(b, 3, uint64(m.Max))
	return pbUint(b, 4, uint64(m.Wait))
}

// ParseFetchMany parses a FETCH_MANY body: 1..MaxManyQueues different queues, each with its proof.
func ParseFetchMany(p []byte) (FetchManyFrame, error) {
	var m FetchManyFrame
	seen := map[string]bool{}
	err := pbWalk(p, func(num protowire.Number, typ protowire.Type, v uint64, s []byte) error {
		switch num {
		case 1:
			if typ != protowire.VarintType {
				return malformed("fetch-many.req")
			}
			m.Req = v
		case 2:
			if typ != protowire.BytesType || len(m.Queues) >= MaxManyQueues {
				return malformed("fetch-many.queues")
			}
			q, err := parseQueueProof(s)
			if err != nil {
				return err
			}
			if seen[string(q.Queue)] {
				return malformed("fetch-many.queue named twice")
			}
			seen[string(q.Queue)] = true
			m.Queues = append(m.Queues, q)
		case 3:
			if typ != protowire.VarintType || v > math.MaxUint32 {
				return malformed("fetch-many.max")
			}
			m.Max = uint32(v)
		case 4:
			if typ != protowire.VarintType || v > uint64(MaxManyWait/time.Second) {
				return malformed("fetch-many.wait")
			}
			m.Wait = uint32(v)
		}
		return nil
	})
	if err == nil && len(m.Queues) == 0 {
		err = malformed("fetch-many without a queue")
	}
	return m, err
}

func parseQueueProof(p []byte) (QueueProof, error) {
	var q QueueProof
	err := pbWalk(p, func(num protowire.Number, typ protowire.Type, _ uint64, s []byte) error {
		if num > 3 {
			return nil
		}
		if typ != protowire.BytesType {
			return malformed("queue-proof")
		}
		switch num {
		case 1:
			q.Queue = s
		case 2:
			if len(s) > ItemSize {
				return malformed("queue-proof.after")
			}
			q.After = s
		case 3:
			if len(s) > maxAuth {
				return malformed("queue-proof.auth")
			}
			q.Auth = s
		}
		return nil
	})
	if err == nil && (len(q.Queue) != QueueSize || len(q.Auth) == 0) {
		err = malformed("queue-proof without a queue or a proof")
	}
	return q, err
}

// StatusBadPow is what an external sender hears of a missing or insufficient proof of work.
const StatusBadPow = StatusPowRequired

// ExternalStatus is the DEPOSITED status an external sender may see for a mailbox answer
// (services.md §5.1): it tells apart a queue that is gone, a full one and a bad proof of work,
// since only somebody who was given the queue ID can ask about it. Everything else is refused.
func ExternalStatus(status uint32) uint32 {
	switch status {
	case StatusStored, StatusUnknownQueue, StatusFull, StatusTooLarge, StatusBadPow:
		return status
	}
	return StatusRefused
}
