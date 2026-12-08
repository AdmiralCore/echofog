package mailbox

import (
	"context"
	"errors"
	"io"
	"math"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/echofog/echofog-core/internal/v2/keys"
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
	// MaxStandbyWait is the longest wait a reader in standby asks for (services.md 5.1).
	MaxStandbyWait = 120 * time.Second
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
	conn, err := f.Dial.Dial(ctx, anchor)
	if err != nil {
		return Items{}, err
	}
	defer conn.Close()
	return fetchMany(ctx, conn, 1, queues, 0, wait)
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
	m := FetchManyFrame{Req: req, Max: limit, Wait: uint32(min(wait, MaxStandbyWait) / time.Second)}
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
	// Auth is the FETCH proof of the queue (operation OpFetch) over the request number of the frame.
	Auth []byte
}

// FetchManyFrame is FETCH_MANY (0x49). The answer is ITEMS, each item naming its queue.
type FetchManyFrame struct {
	Req    uint64
	Queues []QueueProof
	Max    uint32
	Wait   uint32 // seconds, at most MaxStandbyWait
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
			if typ != protowire.VarintType || v > uint64(MaxStandbyWait/time.Second) {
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

// ManyConn is a Conn that can read many queues with one request.
type ManyConn interface {
	Conn
	FetchMany(ctx context.Context, m FetchManyFrame) (Items, error)
}

// FetchMany reads many queues at once. With nothing to read it parks one waiter on all of them and
// answers with the first deposit into any. A queue the relay does not serve (it does not exist, has
// ended or its proof does not verify: one answer for all three) is named in unknown, and with one in
// the request the answer does not wait (services.md 5.1).
func (s *Server) FetchMany(ctx context.Context, p Peer, m FetchManyFrame) (Items, error) {
	out := Items{Req: m.Req}
	if len(m.Queues) == 0 || len(m.Queues) > MaxManyQueues {
		return out, ErrBadRequest
	}
	reads := make([]QueueProof, 0, len(m.Queues))
	keys := make([]string, 0, len(m.Queues))
	seen := map[string]bool{}
	var unread error
	for _, q := range m.Queues {
		if len(q.Queue) != QueueSize || len(q.After) != 0 && len(q.After) != ItemSize || seen[string(q.Queue)] {
			return out, ErrBadRequest
		}
		seen[string(q.Queue)] = true
		key, err := s.authKeyOf(q.Queue)
		if err != nil {
			s.log.Warn("mailbox: read failed; a queue is passed over", "queue", queueTag(q.Queue), "err", err)
			unread = err
			continue
		}
		if VerifyAuth(key, q.Auth, OpFetch, p.SID, q.Queue, m.Req) != nil {
			out.Unknown = append(out.Unknown, q.Queue)
			continue
		}
		reads = append(reads, q)
		keys = append(keys, string(q.Queue))
	}
	if !s.admit(p.SID) {
		return out, ErrRefused
	}
	limit := int(m.Max)
	if limit == 0 {
		limit = defaultFetchMax
	}
	limit = min(limit, s.lim.FetchItems)
	wait := time.Duration(m.Wait) * time.Second
	if wait <= MaxManyWait {
		wait = min(wait, s.lim.FetchWait)
	} else {
		wait = min(wait, MaxStandbyWait) // a reader in standby asks rarely
	}
	if len(reads) == 0 {
		wait = 0
	}
	deadline := s.now().Add(wait)
	for {
		items, more, ended, err := s.readMany(reads, limit)
		if err != nil {
			return out, err
		}
		out.Items, out.More = items, more
		if len(ended) > 0 {
			out.Unknown = append(out.Unknown, ended...)
		}
		// with nothing to give, the queue that could not be read is the answer
		if unread != nil && len(items) == 0 && len(out.Unknown) == 0 {
			return Items{Req: m.Req}, unread
		}
		if len(items) > 0 || len(out.Unknown) > 0 || wait <= 0 || !s.now().Before(deadline) {
			return out, nil
		}
		w, ok := s.addWaiter(keys...)
		if !ok {
			return out, nil
		}
		// a deposit between the read above and the waiter is seen here
		items, more, ended, err = s.readMany(reads, limit)
		if err != nil || len(items) > 0 || len(ended) > 0 {
			s.removeWaiter(w)
			out.Items, out.More, out.Unknown = items, more, ended
			return out, err
		}
		select {
		case <-w.ch:
		case <-s.aft(min(max(deadline.Sub(s.now()), 0), wait)):
		case <-ctx.Done():
			s.removeWaiter(w)
			return out, ctx.Err()
		}
		s.removeWaiter(w)
	}
}

// readMany fills one page from the queues, in their order; ended are those that are no more.
func (s *Server) readMany(reads []QueueProof, limit int) (out []Item, more bool, ended [][]byte, err error) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.pruneExpiredLocked(now); err != nil {
		return nil, false, nil, err
	}
	var (
		used   int
		failed error // a queue that cannot be read does not take the letters of the others with it
	)
	for _, q := range reads {
		rec, err := s.loadQueueLocked(q.Queue, now)
		if errors.Is(err, ErrUnknownQueue) {
			ended = append(ended, q.Queue)
			continue
		}
		var items []Item
		var left bool
		switch {
		case err != nil:
		case len(out) >= limit:
			left = rec.Count > 0
		default:
			items, left, err = s.pageLocked(q.Queue, rec, q.After, limit-len(out), now, &used)
		}
		if err != nil {
			s.log.Warn("mailbox: read failed; a queue is passed over", "queue", queueTag(q.Queue), "err", err)
			failed = err
			continue
		}
		for i := range items {
			items[i].Queue = append([]byte(nil), q.Queue...)
		}
		out, more = append(out, items...), more || left
	}
	if len(out) == 0 && len(ended) == 0 && failed != nil {
		return nil, false, nil, failed
	}
	return out, more, ended, nil
}
