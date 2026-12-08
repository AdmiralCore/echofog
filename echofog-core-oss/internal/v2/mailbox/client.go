package mailbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	mrand "math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/retry"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// Conn is one mailbox/2 session as a client uses it: one request at a time per call, errors for
// ERROR frames and closed streams. StreamConn is the implementation over a stream.
type Conn interface {
	// SID is the session id FETCH and ACK auth is bound to (services.md 5.2).
	SID() [16]byte
	CreateQueue(ctx context.Context, m QueueCreate) (expires uint64, err error)
	Deposit(ctx context.Context, m Deposit) (Deposited, error)
	Forward(ctx context.Context, m Forward) (Deposited, error)
	Fetch(ctx context.Context, m Fetch) (Items, error)
	Ack(ctx context.Context, m Ack) error
	Close() error
}

// Dialer opens a mailbox/2 session with a device (a mailbox relay M or a forwarding relay F).
type Dialer interface {
	Dial(ctx context.Context, device [32]byte) (Conn, error)
}

// Target is where a sender puts a message: a queue on a mailbox relay M.
type Target struct {
	// Relay is M's device ID; HS is M's handshake static key from its card (the deposit is sealed to it).
	Relay [32]byte
	HS    []byte
	Queue []byte
	// Public queues need proof of work of PowBits (services.md 5.2).
	Public  bool
	PowBits uint32
	// RelayCard is M's card when F cannot know it (an unlisted relay); optional.
	RelayCard []byte
}

// ErrTooLarge is a blob above 64 KiB.
var ErrTooLarge = errors.New("mailbox: blob above 64 KiB")

// Sender deposits blobs through a forwarding relay F (services.md 5.3).
type Sender struct {
	Dial Dialer
	Rand io.Reader
}

// Deposit seals a DEPOSIT for M, sends FORWARD to F and returns M's DEPOSITED status. For a public
// queue it first finds the proof of work; ctx cancels the search. An error means F could not be
// used (the caller picks another F); a status other than StatusStored is M's answer.
func (s *Sender) Deposit(ctx context.Context, via [32]byte, t Target, blob []byte) (uint32, error) {
	if len(blob) > MaxBlob {
		return 0, ErrTooLarge
	}
	if len(t.Queue) != QueueSize || len(t.HS) != 32 {
		return 0, ErrBadRequest
	}
	dep := Deposit{Req: 1, Queue: t.Queue, Blob: blob}
	if t.Public {
		if t.PowBits > MaxPowBits {
			return 0, ErrBadRequest
		}
		pow, err := minePow(ctx, t.Queue, blob, t.PowBits)
		if err != nil {
			return 0, err
		}
		dep.Pow = pow
	}
	rnd := s.Rand
	if rnd == nil {
		rnd = rand.Reader
	}
	eph := make([]byte, 32)
	if _, err := io.ReadFull(rnd, eph); err != nil {
		return 0, err
	}
	sealed, err := SealForward(eph, t.HS, dep.Append(nil))
	zero(eph)
	if err != nil {
		return 0, err
	}
	t0 := time.Now()
	conn, err := s.Dial.Dial(ctx, via)
	dialed := time.Since(t0)
	if err != nil {
		slog.Info("mailbox: deposit dial failed", "after", dialed.Round(time.Millisecond), "err", err)
		return 0, err
	}
	defer conn.Close()
	d, err := conn.Forward(ctx, Forward{Req: 1, Relay: t.Relay[:], RelayCard: t.RelayCard, Sealed: sealed})
	if took := time.Since(t0); took > 2*time.Second {
		slog.Info("mailbox: deposit slow", "dial", dialed.Round(time.Millisecond), "total", took.Round(time.Millisecond), "err", err)
	}
	if err != nil {
		return 0, err
	}
	return d.Status, nil
}

// DepositProved deposits blob on an open connection to the relay of a public queue, with the proof of
// work the relay asks for; the status is the relay's answer.
func DepositProved(ctx context.Context, conn Conn, queue, blob []byte) (uint32, error) {
	dep := Deposit{Req: 1, Queue: queue, Blob: blob}
	got, err := conn.Deposit(ctx, dep)
	if err != nil || got.Status != StatusPowRequired {
		return got.Status, err
	}
	if dep.Pow, err = minePow(ctx, queue, blob, DefaultPowBits); err != nil {
		return 0, err
	}
	dep.Req = 2
	got, err = conn.Deposit(ctx, dep)
	return got.Status, err
}

// minePow finds a proof of work of bits leading zero bits for a deposit (services.md 5.2). The cost is
// about 2^bits hashes; ctx is looked at every few thousand.
func minePow(ctx context.Context, queue, blob []byte, bits uint32) (uint64, error) {
	blobHash := hashBlob(blob)
	for pow := uint64(0); ; pow++ {
		if pow&0xfff == 0 {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
		}
		if h := powHash(queue, blobHash, pow); LeadingZeroBits(h[:]) >= int(bits) {
			return pow, nil
		}
	}
}

// ---- the recipient ----------------------------------------------------------------------------

// QueueRef names a queue of the recipient on one of its anchors.
type QueueRef struct {
	Relay   [32]byte
	Queue   [QueueSize]byte
	Expires time.Time
	Role    QueueRole
	// Name tells queues of one role apart: the space or the link; empty for private and recovery.
	Name string
}

// Slot is a queue the recipient wants on each of its anchors, besides the private and the recovery
// queue that it always keeps.
type Slot struct {
	Role QueueRole `json:"role"`
	Name string    `json:"name"`
	// Public queues take deposits with proof of work of PowBits.
	Public  bool   `json:"public,omitempty"`
	PowBits uint32 `json:"pow_bits,omitempty"`
	// Until ends a link queue with its link.
	Until time.Time `json:"until,omitzero"`
}

// ReceiverConfig configures a Receiver.
type ReceiverConfig struct {
	Store store.KV
	Dial  Dialer
	// Anchors are the anchors the account receives mail on now, the first one preferred. While the
	// list is empty the queues are left as they are.
	Anchors func() [][32]byte
	// Reachable is told after each round with an anchor whether it answered.
	Reachable func(anchor [32]byte, ok bool)
	// Suspended says nothing is to be fetched.
	Suspended func() bool
	// After supplies the pauses of Run; nil means time.After.
	After func(time.Duration) <-chan time.Time
	Now   func() time.Time
	Rand  io.Reader
	// Handle processes one blob and says whether it may be acknowledged: true once it is handled (or
	// can never be), false to see it again later. It is called for one blob at a time. It is not needed
	// with HandleBatch.
	Handle func(ctx context.Context, blob []byte) bool
	// HandleBatch, when set, is given instead of Handle all the blobs of one answer of an anchor
	// together and says of each whether it may be acknowledged. It is called for one answer at a time.
	HandleBatch func(ctx context.Context, blobs [][]byte, stored []uint64) []bool
	// Handling, when set, is told of every blob before the handler has it, with the slot of its queue.
	Handling func(role QueueRole, name string, blob []byte)
	// Taken, when set, is told of every blob the handler took and the slot of the queue it lay in.
	Taken func(role QueueRole, name string, blob []byte)
	// Announce is called with each new current queue, so that contacts can be told (services.md 5.2).
	Announce func(QueueRef)
	// Limited says the node is in background=limited mode: no long-poll.
	Limited func() bool
	// Standby says the node is a phone with the screen off: the long poll waits as long as an anchor holds one.
	Standby func() bool
	// Wait is the long-poll time; zero means 30 s.
	Wait time.Duration
}

const (
	queuePrefix = "q:"
	slotPrefix  = "s:"
	// rotateMin and rotateSpan give uniform(20, 28) hours for the private queue (services.md 5.2).
	rotateMin  = 20 * time.Hour
	rotateSpan = 8 * time.Hour
	// retireAfter keeps a replaced private queue, and every queue of a former anchor, read for 7 days.
	retireAfter = 7 * 24 * time.Hour
	// queueDays is the life asked of a private queue: a rotation period plus the 7 days of the old one.
	queueDays = 9
	// renewBelow replaces a recovery or space queue (30 days) once less than this is left of it.
	renewBelow = 16 * 24 * time.Hour

	maxSlotName = 128
	fetchPage   = 100
	// maxPollPages bounds the pages of one round over one chunk of queues.
	maxPollPages = 40

	// maintainEvery is how often Run looks for queues that are due.
	maintainEvery = 5 * time.Second
	// limitedPause is how often a node in background=limited mode looks at its queues.
	limitedPause = 5 * time.Minute
	// holdRetry is when a blob the handler did not take is offered again; while only such blobs are
	// there, the anchor is asked every holdPause instead of long-polling.
	holdRetry = 30 * time.Second
	holdPause = 2 * time.Second
	// Every round downloads what was left once more: past holdCheap bytes of it the anchor is read again only
	// after holdRetry, whatever else came.
	holdCheap = 64 << 10
)

// reconnectPause is the pause before the next try to reach an anchor after attempt failed ones:
// 1, 2, 4, 8, then 23 s, each ±30 %: an anchor that is away is tried every 16 to 30 s.
func reconnectPause(attempt int) time.Duration {
	steps := [...]time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 23 * time.Second}
	base := steps[min(max(attempt, 0), len(steps)-1)]
	return base*7/10 + mrand.N(base*6/10+1)
}

// queueState is one stored queue of the recipient.
type queueState struct {
	Relay    [32]byte  `json:"relay"`
	Queue    [16]byte  `json:"queue"`
	Seed     [32]byte  `json:"seed"` // Ed25519 seed of the queue's auth key
	Role     QueueRole `json:"role,omitempty"`
	Name     string    `json:"name,omitempty"`
	Created  int64     `json:"created"`
	Expires  int64     `json:"expires"`
	RotateAt int64     `json:"rotate_at"`
	Old      bool      `json:"old,omitempty"`
	RetireAt int64     `json:"retire_at,omitempty"`
	// Left marks a queue of an anchor that is no longer one of the account's.
	Left bool `json:"left,omitempty"`
}

func (q *queueState) ref() QueueRef {
	return QueueRef{Relay: q.Relay, Queue: q.Queue, Expires: time.Unix(q.Expires, 0), Role: q.Role, Name: q.Name}
}

func (q *queueState) of(role QueueRole, name string) bool { return q.Role == role && q.Name == name }

// replace stops q being current; it is read until its role lets it go.
func (q *queueState) replace(now time.Time) {
	q.Old, q.RetireAt = true, q.Expires
	if q.Role == RolePrivate {
		q.RetireAt = min(q.Expires, now.Add(retireAfter).Unix())
	}
}

type slotKey struct {
	role QueueRole
	name string
}

// Receiver owns the recipient's queues on its anchors: it creates them, rotates them, keeps a long
// poll on each anchor and acknowledges what was handled.
type Receiver struct {
	cfg ReceiverConfig
	rnd io.Reader
	req atomic.Uint64

	maintainMu sync.Mutex // one maintenance at a time
	handleMu   sync.Mutex // one blob at a time

	mu     sync.Mutex
	queues map[queueID]*queueState
	slots  map[slotKey]Slot
	polls  map[[32]byte]context.CancelFunc // the long polls under way, by anchor
	woke   chan struct{}                   // closed and replaced by Wake
	kick   chan struct{}                   // a slot changed
}

// NewReceiver builds a Receiver over its stored queues.
func NewReceiver(cfg ReceiverConfig) (*Receiver, error) {
	if cfg.Store == nil || cfg.Dial == nil || cfg.Anchors == nil || cfg.Now == nil || (cfg.Handle == nil && cfg.HandleBatch == nil) {
		return nil, fmt.Errorf("%w: Store, Dial, Anchors, Now and a handler are required", ErrBadRequest)
	}
	if cfg.After == nil {
		cfg.After = time.After
	}
	r := &Receiver{cfg: cfg, rnd: cfg.Rand, queues: map[queueID]*queueState{}, slots: map[slotKey]Slot{},
		polls: map[[32]byte]context.CancelFunc{}, woke: make(chan struct{}), kick: make(chan struct{}, 1)}
	if r.rnd == nil {
		r.rnd = rand.Reader
	}
	err := scanAll(cfg.Store, queuePrefix, func(raw []byte) {
		var q queueState
		if json.Unmarshal(raw, &q) == nil {
			if q.Role == 0 {
				q.Role = RolePrivate
			}
			r.queues[q.id()] = &q
		}
	})
	if err != nil {
		return nil, err
	}
	err = scanAll(cfg.Store, slotPrefix, func(raw []byte) {
		var s Slot
		if json.Unmarshal(raw, &s) == nil {
			r.slots[slotKey{s.Role, s.Name}] = s
		}
	})
	if err != nil {
		return nil, err
	}
	return r, nil
}

func scanAll(kv store.KV, prefix string, each func([]byte)) error {
	var after []byte
	for {
		var (
			page []store.Entry
			err  error
		)
		if after == nil {
			page, err = kv.Scan([]byte(prefix), store.MaxScanLimit)
		} else {
			page, err = kv.ScanFrom([]byte(prefix), after, store.MaxScanLimit)
		}
		if err != nil {
			return err
		}
		for _, e := range page {
			each(e.Value)
		}
		if len(page) < store.MaxScanLimit {
			return nil
		}
		after = page[len(page)-1].Key
	}
}

// queueID names a stored queue: a logical queue has the same queue ID on both anchors
// (services.md 4.2.1), and each anchor holds a queue of its own under it.
type queueID struct {
	relay [32]byte
	queue [16]byte
}

func (q *queueState) id() queueID { return queueID{q.Relay, q.Queue} }

func queueKeyOf(id queueID) []byte {
	return []byte(queuePrefix + hex.EncodeToString(id.queue[:]) + hex.EncodeToString(id.relay[:]))
}

func slotKeyOf(k slotKey) []byte { return fmt.Appendf(nil, "%s%d:%s", slotPrefix, k.role, k.name) }

func (r *Receiver) save(q *queueState) error {
	raw, err := json.Marshal(q)
	if err != nil {
		return err
	}
	return r.cfg.Store.Put(queueKeyOf(q.id()), raw)
}

func (r *Receiver) forgetLocked(id queueID) {
	delete(r.queues, id)
	_ = r.cfg.Store.Delete(queueKeyOf(id))
}

func (r *Receiver) anchors() [][32]byte {
	var out [][32]byte
	for _, a := range r.cfg.Anchors() {
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// currentLocked returns the current queue of a slot on an anchor.
func (r *Receiver) currentLocked(k slotKey, anchor [32]byte, now time.Time) *queueState {
	for _, q := range r.queues {
		if !q.Old && q.Relay == anchor && q.of(k.role, k.name) && now.Unix() < q.Expires {
			return q
		}
	}
	return nil
}

// Anchors returns the anchors in force, the preferred one first.
func (r *Receiver) Anchors() [][32]byte { return r.anchors() }

// Queues returns the current private queue on each anchor, the preferred anchor first.
func (r *Receiver) Queues() []QueueRef { return r.Current(RolePrivate, "") }

// Current returns the current queues of a slot, in the order of the anchors.
func (r *Receiver) Current(role QueueRole, name string) []QueueRef {
	anchors := r.anchors()
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []QueueRef
	for _, a := range anchors {
		if q := r.currentLocked(slotKey{role, name}, a, r.cfg.Now()); q != nil {
			out = append(out, q.ref())
		}
	}
	return out
}

// Open asks for a queue of s on each anchor; the next round makes it. A link slot ends at s.Until.
// Opening a slot again changes what its next queues are.
func (r *Receiver) Open(s Slot) error {
	switch {
	case s.Role != RoleLink && s.Role != RoleSpace, s.Name == "", len(s.Name) > maxSlotName, s.PowBits > MaxPowBits,
		s.Role == RoleLink && !s.Until.After(r.cfg.Now()):
		return ErrBadRequest
	}
	k := slotKey{s.Role, s.Name}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.cfg.Store.Put(slotKeyOf(k), raw); err != nil {
		return err
	}
	r.slots[k] = s
	r.kickRun()
	return nil
}

// CloseSlot ends the queues of a slot: they are not read any more. What lies in them ends with their
// lifetime on the anchor.
func (r *Receiver) CloseSlot(role QueueRole, name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closeSlotLocked(slotKey{role, name})
}

func (r *Receiver) closeSlotLocked(k slotKey) error {
	if err := r.cfg.Store.Delete(slotKeyOf(k)); err != nil {
		return err
	}
	delete(r.slots, k)
	for id, q := range r.queues {
		if q.of(k.role, k.name) {
			r.cancelPollLocked(q.Relay)
			r.forgetLocked(id)
		}
	}
	return nil
}

// Rotate replaces the current queues of a slot at the next round, as after a member of a space was
// removed.
func (r *Receiver) Rotate(role QueueRole, name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var errs []error
	for _, q := range r.queues {
		if !q.Old && q.of(role, name) && role != RoleLink {
			q.RotateAt = r.cfg.Now().Unix()
			errs = append(errs, r.save(q))
		}
	}
	r.kickRun()
	return errors.Join(errs...)
}

func (r *Receiver) kickRun() {
	select {
	case r.kick <- struct{}{}:
	default:
	}
}

// Wake ends the pauses and the long polls of Run: the network came back, or the app came to the front.
func (r *Receiver) Wake() {
	r.mu.Lock()
	close(r.woke)
	r.woke = make(chan struct{})
	for a := range r.polls {
		r.cancelPollLocked(a)
	}
	r.mu.Unlock()
	r.kickRun()
}

func (r *Receiver) cancelPollLocked(anchor [32]byte) {
	if cancel := r.polls[anchor]; cancel != nil {
		cancel()
		delete(r.polls, anchor)
	}
}

// ---- maintenance ------------------------------------------------------------------------------

type dueQueue struct {
	slot   Slot
	anchor [32]byte
}

// sweepLocked forgets what ended and returns the queues that are to be made.
func (r *Receiver) sweepLocked(anchors [][32]byte, now time.Time) []dueQueue {
	for k, s := range r.slots {
		if k.role == RoleLink && !now.Before(s.Until) {
			_ = r.closeSlotLocked(k)
		}
	}
	// a queue that ended on the relay (the node was off for longer than it lives) is forgotten
	for id, q := range r.queues {
		if now.Unix() >= q.Expires || q.Old && now.Unix() >= q.RetireAt {
			r.forgetLocked(id)
		}
	}
	if len(anchors) == 0 {
		return nil
	}
	for _, q := range r.queues {
		switch in := slices.Contains(anchors, q.Relay); {
		case !in && !q.Left:
			if !q.Old {
				q.replace(now)
			}
			q.Left, q.RetireAt = true, min(q.RetireAt, now.Add(retireAfter).Unix())
			_ = r.save(q)
		case in && q.Left:
			// the anchor is back: its queue is current again when it is not due and nothing took its place
			q.Left = false
			if now.Unix() < q.RotateAt && r.currentLocked(slotKey{q.Role, q.Name}, q.Relay, now) == nil {
				q.Old, q.RetireAt = false, 0
			} else {
				q.replace(now)
			}
			_ = r.save(q)
		}
	}
	wanted := []Slot{{Role: RolePrivate}, {Role: RoleRecovery}}
	for _, s := range r.slots {
		wanted = append(wanted, s)
	}
	slices.SortFunc(wanted[2:], func(a, b Slot) int {
		if a.Role != b.Role {
			return int(a.Role) - int(b.Role)
		}
		return strings.Compare(a.Name, b.Name)
	})
	var due []dueQueue
	for _, s := range wanted {
		for _, a := range anchors {
			if q := r.currentLocked(slotKey{s.Role, s.Name}, a, now); q == nil || now.Unix() >= q.RotateAt {
				due = append(due, dueQueue{s, a})
			}
		}
	}
	return due
}

// maintain retires and creates queues. An anchor that cannot be reached is tried again next time.
func (r *Receiver) maintain(ctx context.Context) error {
	r.maintainMu.Lock()
	defer r.maintainMu.Unlock()
	anchors := r.anchors()
	r.mu.Lock()
	due := r.sweepLocked(anchors, r.cfg.Now())
	r.mu.Unlock()
	byAnchor := map[[32]byte][]dueQueue{}
	for _, d := range due {
		byAnchor[d.anchor] = append(byAnchor[d.anchor], d)
	}
	// the anchors are dialed at once and served as they answer; the queues are made one by one, so
	// that a queue on the second anchor takes the ID of its twin
	type dialed struct {
		anchor [32]byte
		conn   Conn
		err    error
	}
	answers := make(chan dialed, len(byAnchor))
	for anchor := range byAnchor {
		go func() {
			conn, err := r.cfg.Dial.Dial(ctx, anchor)
			answers <- dialed{anchor, conn, err}
		}()
	}
	var errs []error
	for range byAnchor {
		a := <-answers
		if a.err != nil {
			r.reachable(a.anchor, false)
			errs = append(errs, fmt.Errorf("mailbox: anchor %x: %w", a.anchor[:4], a.err))
			continue
		}
		for _, d := range byAnchor[a.anchor] {
			if err := r.create(ctx, a.conn, d); err != nil {
				errs = append(errs, err)
				break
			}
		}
		a.conn.Close()
	}
	return errors.Join(errs...)
}

// twin returns the current queue of a slot on another anchor, when it is not due: its ID is the ID
// of the logical queue.
func (r *Receiver) twin(k slotKey, anchor [32]byte, now time.Time) *queueState {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, q := range r.queues {
		if !q.Old && !q.Left && q.Relay != anchor && q.of(k.role, k.name) && now.Unix() < q.RotateAt {
			c := *q
			return &c
		}
	}
	return nil
}

// served says whether the anchor serves the queue.
func served(ctx context.Context, conn Conn, req uint64, q queueState) bool {
	items, err := fetchMany(ctx, conn, req, []QueueAuth{{Queue: q.Queue, Seed: q.Seed}}, 1, 0)
	return err == nil && len(items.Unknown) == 0
}

// create makes the new current queue of a slot on an anchor.
func (r *Receiver) create(ctx context.Context, conn Conn, d dueQueue) error {
	now := r.cfg.Now()
	q := queueState{Relay: d.anchor, Role: d.slot.Role, Name: d.slot.Name}
	var span [8]byte
	for _, b := range [][]byte{q.Queue[:], q.Seed[:], span[:]} {
		if _, err := io.ReadFull(r.rnd, b); err != nil {
			return err
		}
	}
	twin := r.twin(slotKey{q.Role, q.Name}, d.anchor, now)
	if twin != nil {
		q.Queue, q.Seed = twin.Queue, twin.Seed
	}
	days := uint32(MaxQueueDays)
	switch d.slot.Role {
	case RolePrivate:
		days = queueDays
	case RoleLink:
		day := 24 * time.Hour
		days = uint32(min(max((d.slot.Until.Sub(now)+day-1)/day, 1), MaxQueueDays))
	}
	signer, err := keys.NewEd25519Signer(q.Seed[:])
	if err != nil {
		return err
	}
	expires, err := conn.CreateQueue(ctx, QueueCreate{Req: r.req.Add(1), Queue: q.Queue[:], AuthKey: signer.Public().Key(),
		TTL: days, Public: d.slot.Public, PowBits: d.slot.PowBits})
	if err != nil {
		// an anchor that came back may hold the queue of the twin still
		if twin == nil || !served(ctx, conn, r.req.Add(1), q) {
			return fmt.Errorf("mailbox: creating a queue: %w", err)
		}
		expires = uint64(twin.Expires)
	}
	q.Created, q.Expires = now.Unix(), int64(expires)
	switch d.slot.Role {
	case RolePrivate:
		q.RotateAt = now.Add(rotateMin + time.Duration(binary.BigEndian.Uint64(span[:])%uint64(rotateSpan))).Unix()
	case RoleLink:
		q.RotateAt = q.Expires
	default:
		q.RotateAt = time.Unix(q.Expires, 0).Add(-renewBelow).Unix()
	}
	if twin != nil {
		q.RotateAt = twin.RotateAt // the two are replaced together
	}
	k := slotKey{q.Role, q.Name}
	r.mu.Lock()
	if _, open := r.slots[k]; !open && (k.role == RoleLink || k.role == RoleSpace) {
		r.mu.Unlock()
		return nil // closed meanwhile
	}
	cur := r.currentLocked(k, d.anchor, now)
	if err := r.save(&q); err != nil {
		r.mu.Unlock()
		return err
	}
	if cur != nil {
		cur.replace(now)
		_ = r.save(cur)
	}
	r.queues[q.id()] = &q
	r.cancelPollLocked(d.anchor) // the poll under way does not read the new queue
	r.kickRun()                  // an anchor that had no queue has no poll yet
	r.mu.Unlock()
	if r.cfg.Announce != nil {
		r.cfg.Announce(q.ref())
	}
	return nil
}

// ---- fetching ---------------------------------------------------------------------------------

func (r *Receiver) reachable(anchor [32]byte, ok bool) {
	if r.cfg.Reachable != nil {
		r.cfg.Reachable(anchor, ok)
	}
}

func (r *Receiver) limited() bool { return r.cfg.Limited != nil && r.cfg.Limited() }

func (r *Receiver) suspended() bool { return r.cfg.Suspended != nil && r.cfg.Suspended() }

func (r *Receiver) wait() time.Duration {
	switch w := r.cfg.Wait; {
	case r.limited():
		return 0
	case r.cfg.Standby != nil && r.cfg.Standby():
		return MaxStandbyWait - 5*time.Second // under the time an anchor holds a poll
	case w == 0:
		return MaxManyWait
	default:
		return min(max(w, time.Second), MaxManyWait)
	}
}

// fetched is the anchors that hold queues of the recipient.
func (r *Receiver) fetched() [][32]byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out [][32]byte
	for _, q := range r.queues {
		if !slices.Contains(out, q.Relay) {
			out = append(out, q.Relay)
		}
	}
	return out
}

// queuesOn returns the queues to read on an anchor: the current ones first, private before the
// others, then the replaced ones, the newest first.
func (r *Receiver) queuesOn(anchor [32]byte) []QueueAuth {
	order := map[QueueRole]int{RolePrivate: 0, RoleRecovery: 1, RoleLink: 2, RoleSpace: 3}
	r.mu.Lock()
	var qs []queueState
	for _, q := range r.queues {
		if q.Relay == anchor {
			qs = append(qs, *q)
		}
	}
	r.mu.Unlock()
	slices.SortFunc(qs, func(a, b queueState) int {
		switch {
		case a.Old != b.Old:
			if a.Old {
				return 1
			}
			return -1
		case !a.Old && a.Role != b.Role:
			return order[a.Role] - order[b.Role]
		case a.Created != b.Created:
			return int(b.Created - a.Created)
		}
		return slices.Compare(a.Queue[:], b.Queue[:])
	})
	out := make([]QueueAuth, len(qs))
	for i, q := range qs {
		out[i] = QueueAuth{Role: q.Role, Queue: q.Queue, Seed: q.Seed}
	}
	return out
}

// roundResult counts the blobs taken and left, and the queues the anchor turned out not to serve.
type roundResult struct{ taken, left, leftBytes, lost int }

func index(chunk []QueueAuth) map[string]*QueueAuth {
	byID := map[string]*QueueAuth{}
	for i := range chunk {
		byID[string(chunk[i].Queue[:])] = &chunk[i]
	}
	return byID
}

// drop forgets the queues the anchor does not serve; the next maintenance makes a current one anew.
// It returns the others, in a slice of its own.
func (r *Receiver) drop(anchor [32]byte, chunk []QueueAuth, unknown [][]byte) []QueueAuth {
	gone := func(q QueueAuth) bool {
		return slices.ContainsFunc(unknown, func(u []byte) bool { return bytes.Equal(u, q.Queue[:]) })
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var kept []QueueAuth
	for _, q := range chunk {
		if gone(q) {
			r.forgetLocked(queueID{anchor, q.Queue})
		} else {
			kept = append(kept, q)
		}
	}
	r.kickRun()
	return kept
}

// fetched is an item of one answer: its queue, its ID and its key among the held ones.
type fetched struct {
	queue *QueueAuth
	id    []byte
	key   string
}

// handle passes the blobs of one answer to the handler and returns which may be acknowledged.
func (r *Receiver) handle(ctx context.Context, blobs [][]byte, stored []uint64) []bool {
	if len(blobs) == 0 {
		return nil
	}
	r.handleMu.Lock()
	defer r.handleMu.Unlock()
	if r.cfg.HandleBatch != nil {
		return r.cfg.HandleBatch(ctx, blobs, stored)
	}
	taken := make([]bool, len(blobs))
	for i, b := range blobs {
		taken[i] = r.cfg.Handle(ctx, b)
	}
	return taken
}

// tellSlots tells fn of the blobs and their slots; with taken, of what the handler took only.
func (r *Receiver) tellSlots(fn func(QueueRole, string, []byte), anchor [32]byte, batch []fetched, blobs [][]byte, taken []bool) {
	if fn == nil {
		return
	}
	for i, f := range batch {
		if taken != nil && (i >= len(taken) || !taken[i]) {
			continue
		}
		r.mu.Lock()
		q := r.queues[queueID{anchor, f.queue.Queue}]
		var role QueueRole
		var name string
		if q != nil {
			role, name = q.Role, q.Name
		}
		r.mu.Unlock()
		if q != nil {
			fn(role, name, blobs[i])
		}
	}
}

// round reads every queue of an anchor over conn and acknowledges what the handler took. The first
// request waits up to wait for something to come; fetching ends with pctx, the handling with ctx.
// held, when not nil, remembers the blobs not taken, so that they are offered again only later.
func (r *Receiver) round(ctx, pctx context.Context, anchor [32]byte, conn Conn, wait time.Duration, held map[string]time.Time) (roundResult, error) {
	var res roundResult
	all := r.queuesOn(anchor)
	for chunk := range slices.Chunk(all, MaxManyQueues) {
		byID := index(chunk)
		for page := 0; page < maxPollPages; page++ {
			items, err := fetchMany(pctx, conn, r.req.Add(1), chunk, fetchPage, wait)
			if err != nil {
				return res, fmt.Errorf("mailbox: fetch: %w", err)
			}
			wait = 0 // only the first request of a round waits
			if len(items.Unknown) > 0 {
				chunk = r.drop(anchor, chunk, items.Unknown)
				byID = index(chunk)
				res.lost += len(items.Unknown)
			}
			var (
				batch  []fetched
				blobs  [][]byte
				stored []uint64 // when each lay down on the anchor
			)
			for _, it := range items.Items {
				q := byID[string(it.Queue)]
				if q == nil {
					continue
				}
				// the next page starts after this item whether or not it is taken: items the handler
				// leaves must not hide the ones behind them
				q.After = it.ID
				key := string(it.Queue) + string(it.ID)
				if held != nil && r.cfg.Now().Before(held[key]) {
					res.left++
					res.leftBytes += len(it.Blob)
					continue
				}
				batch = append(batch, fetched{q, it.ID, key})
				blobs = append(blobs, it.Blob)
				stored = append(stored, it.Stored)
			}
			// An item the handler did not process stays on the relay for a later attempt until its
			// expiry (services.md 5.3.4, K9). Only a processed item is acknowledged.
			r.tellSlots(r.cfg.Handling, anchor, batch, blobs, nil)
			taken := r.handle(WithStored(ctx, blobs, stored), blobs, stored)
			acks := map[*QueueAuth][][]byte{}
			for i, f := range batch {
				if i < len(taken) && taken[i] {
					acks[f.queue] = append(acks[f.queue], f.id)
					res.taken++
					delete(held, f.key)
					continue
				}
				res.left++
				res.leftBytes += len(blobs[i])
				if held != nil {
					held[f.key] = r.cfg.Now().Add(holdRetry)
				}
			}
			defer r.tellSlots(r.cfg.Taken, anchor, batch, blobs, taken) // after the acknowledgements
			for q, ids := range acks {
				signer, err := keys.NewEd25519Signer(q.Seed[:])
				if err != nil {
					return res, err
				}
				req := r.req.Add(1)
				if err := conn.Ack(ctx, Ack{Req: req, Queue: q.Queue[:], IDs: ids,
					Auth: signer.Sign(AuthInput(OpAck, conn.SID(), q.Queue[:], req))}); err != nil {
					return res, fmt.Errorf("mailbox: ack: %w", err)
				}
			}
			if !items.More || len(items.Items) == 0 || len(chunk) == 0 {
				break
			}
		}
	}
	return res, nil
}

// Tick makes the queues that are due, then reads every anchor once, all at the same time: with
// nothing to read each waits as long as a long poll. Errors are joined.
func (r *Receiver) Tick(ctx context.Context) error {
	errs := []error{r.maintain(ctx)}
	var (
		wg sync.WaitGroup
		mu sync.Mutex
	)
	for _, anchor := range r.fetched() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			conn, err := r.cfg.Dial.Dial(ctx, anchor)
			if err == nil {
				defer conn.Close()
				_, err = r.round(ctx, ctx, anchor, conn, r.wait(), nil)
			}
			r.reachable(anchor, err == nil)
			if err != nil {
				mu.Lock()
				errs = append(errs, fmt.Errorf("mailbox: anchor %x: %w", anchor[:4], err))
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

// Run makes the queues that are due and keeps a long poll on every anchor until ctx ends.
func (r *Receiver) Run(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	running := map[[32]byte]chan struct{}{} // closed when the loop of the anchor has ended
	maintaining := make(chan struct{}, 1)   // held while queues are made
	for ctx.Err() == nil {
		r.mu.Lock()
		woke := r.woke
		r.mu.Unlock()
		if !r.suspended() {
			// beside the polls: an anchor that does not answer must not hold up the letters of another
			select {
			case maintaining <- struct{}{}:
				wg.Add(1)
				go func() {
					defer wg.Done()
					defer func() { <-maintaining }()
					_ = r.maintain(ctx) // an anchor that failed is reported through Reachable and tried again
				}()
			default:
			}
			for _, anchor := range r.fetched() {
				if done := running[anchor]; done != nil {
					select {
					case <-done:
					default:
						continue
					}
				}
				done := make(chan struct{})
				running[anchor] = done
				wg.Add(1)
				go func() {
					defer wg.Done()
					defer close(done)
					r.poll(ctx, anchor)
				}()
			}
		}
		pause := maintainEvery
		if r.suspended() || r.limited() {
			pause = limitedPause
		}
		select {
		case <-ctx.Done():
		case <-r.cfg.After(pause):
		case <-r.kick:
		case <-woke:
		}
	}
}

// poll keeps one long poll on an anchor over one connection, until the anchor holds no queue.
func (r *Receiver) poll(ctx context.Context, anchor [32]byte) {
	var (
		conn    Conn
		attempt int
		held    = map[string]time.Time{}
	)
	drop := func() {
		if conn != nil {
			conn.Close()
			conn = nil
		}
	}
	defer drop()
	pause := func(d time.Duration, woke chan struct{}) {
		select {
		case <-ctx.Done():
		case <-r.cfg.After(d):
		case <-woke:
			attempt = 0
			// the first try after a wake is not made at the instant every other node makes it
			select {
			case <-ctx.Done():
			case <-r.cfg.After(retry.Spread(retry.ReturnSpread)):
			}
		}
	}
	for ctx.Err() == nil {
		r.mu.Lock()
		woke := r.woke
		r.mu.Unlock()
		if !slices.Contains(r.fetched(), anchor) {
			return
		}
		if r.suspended() {
			drop()
			pause(limitedPause, woke)
			continue
		}
		var err error
		if conn == nil {
			if conn, err = r.cfg.Dial.Dial(ctx, anchor); err != nil {
				conn = nil
				r.reachable(anchor, false)
				pause(reconnectPause(attempt), woke)
				attempt++
				continue
			}
		}
		pctx, cancel := context.WithCancel(ctx)
		r.mu.Lock()
		r.polls[anchor] = cancel // before the queues are listed: a queue made later cancels the poll
		r.mu.Unlock()
		wait, started := r.wait(), r.cfg.Now()
		res, err := r.round(ctx, pctx, anchor, conn, wait, held)
		interrupted := pctx.Err() != nil
		r.mu.Lock()
		delete(r.polls, anchor)
		r.mu.Unlock()
		cancel()
		switch {
		case err != nil && interrupted:
			drop() // the stream of an abandoned request is spent
		case err != nil:
			drop()
			r.reachable(anchor, false)
			pause(reconnectPause(attempt), woke)
			attempt++
		default:
			attempt = 0
			r.reachable(anchor, true)
			switch {
			case r.limited():
				drop()
				pause(limitedPause, woke)
			case res.leftBytes > holdCheap:
				pause(holdRetry, woke)
			case res.taken == 0 && res.left > 0:
				pause(holdPause, woke)
			case res.taken == 0 && wait > 0 && r.cfg.Now().Sub(started) < time.Second && !interrupted:
				pause(time.Second, woke) // an anchor with no room for another waiter answers at once
			}
		}
	}
}
