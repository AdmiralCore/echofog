package mailbox

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"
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
	conn, err := f.Dial.Dial(ctx, anchor)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	items, err := fetchMany(ctx, conn, 1, queues, 0, wait)
	return items.Items, err
}

// ErrNoFetchMany is a connection that cannot read many queues at once.
var ErrNoFetchMany = errors.New("mailbox: the connection has no FETCH_MANY")

// fetchMany signs the queues for the session of conn and asks for one page of them.
func fetchMany(ctx context.Context, conn Conn, req uint64, queues []QueueAuth, limit uint32, wait time.Duration) (Items, error) {
	mc, ok := conn.(ManyConn)
	if !ok {
		return Items{}, ErrNoFetchMany
	}
	if len(queues) == 0 || len(queues) > MaxManyQueues {
		return Items{}, ErrBadRequest
	}
	m := FetchManyFrame{Req: req, Max: limit, Wait: uint32(min(wait, MaxManyWait) / time.Second)}
	for _, q := range queues {
		signer, err := keys.NewEd25519Signer(q.Seed[:])
		if err != nil {
			return Items{}, err
		}
		m.Queues = append(m.Queues, QueueProof{Queue: q.Queue[:], After: q.After,
			Auth: signer.Sign(AuthInput(OpFetch, conn.SID(), q.Queue[:], req))})
	}
	return mc.FetchMany(ctx, m)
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

// FetchMany reads many queues at once. With nothing to read it parks one waiter on all of them and
// answers with the first deposit into any. A queue the relay does not know is skipped; a bad proof
// of a queue it knows refuses the whole request.
func (s *Server) FetchMany(ctx context.Context, p Peer, m FetchManyFrame) ([]Item, bool, error) {
	if len(m.Queues) == 0 || len(m.Queues) > MaxManyQueues {
		return nil, false, ErrBadRequest
	}
	reads := make([]QueueProof, 0, len(m.Queues))
	keys := make([]string, 0, len(m.Queues))
	seen := map[string]bool{}
	for _, q := range m.Queues {
		if len(q.Queue) != QueueSize || len(q.After) != 0 && len(q.After) != ItemSize || seen[string(q.Queue)] {
			return nil, false, ErrBadRequest
		}
		seen[string(q.Queue)] = true
		if _, err := s.cfg.Store.Get(queueKey(q.Queue)); errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err := VerifyAuth(s.authKeyOf(q.Queue), q.Auth, OpFetch, p.SID, q.Queue, m.Req); err != nil {
			return nil, false, err
		}
		reads = append(reads, q)
		keys = append(keys, string(q.Queue))
	}
	if !s.admit(p.SID) {
		return nil, false, ErrRefused
	}
	limit := int(m.Max)
	if limit == 0 {
		limit = defaultFetchMax
	}
	limit = min(limit, s.lim.FetchItems)
	wait := min(time.Duration(m.Wait)*time.Second, MaxManyWait, s.lim.FetchWait)
	if len(reads) == 0 {
		wait = 0
	}
	deadline := s.now().Add(wait)
	for {
		items, more, err := s.readMany(reads, limit)
		if err != nil || len(items) > 0 || wait <= 0 || !s.now().Before(deadline) {
			return items, more, err
		}
		w, ok := s.addWaiter(keys...)
		if !ok {
			return items, more, nil
		}
		// a deposit between the read above and the waiter is seen here
		items, more, err = s.readMany(reads, limit)
		if err != nil || len(items) > 0 {
			s.removeWaiter(w)
			return items, more, err
		}
		select {
		case <-w.ch:
		case <-s.aft(min(max(deadline.Sub(s.now()), 0), wait)):
		case <-ctx.Done():
			s.removeWaiter(w)
			return nil, false, ctx.Err()
		}
		s.removeWaiter(w)
	}
}

// readMany fills one page from the queues, in their order.
func (s *Server) readMany(reads []QueueProof, limit int) ([]Item, bool, error) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.pruneExpiredLocked(now); err != nil {
		return nil, false, err
	}
	var (
		out  []Item
		more bool
		used int
	)
	for _, q := range reads {
		rec, err := s.loadQueueLocked(q.Queue, now)
		if errors.Is(err, ErrUnknownQueue) {
			continue
		}
		if err != nil {
			return nil, false, err
		}
		if len(out) >= limit {
			more = more || rec.Count > 0
			continue
		}
		items, left, err := s.pageLocked(q.Queue, rec, q.After, limit-len(out), now, &used)
		if err != nil {
			return nil, false, err
		}
		for i := range items {
			items[i].Queue = append([]byte(nil), q.Queue...)
		}
		out, more = append(out, items...), more || left
	}
	return out, more, nil
}

// FetchMany sends FETCH_MANY; the answer is ITEMS.
func (c *StreamConn) FetchMany(ctx context.Context, m FetchManyFrame) (Items, error) {
	f, err := c.call(ctx, FrameFetchMany, m.Append(nil), m.Req, FrameItems, time.Duration(m.Wait)*time.Second+FetchGrace)
	if err != nil {
		return Items{}, err
	}
	return ParseItems(f.Payload)
}
