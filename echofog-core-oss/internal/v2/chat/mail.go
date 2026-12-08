package chat

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// MailTarget is where a contact receives mail while away: the newest queue it announced.
type MailTarget struct {
	Relay     [32]byte // device ID of the mailbox relay M
	Queue     [16]byte
	NotAfter  time.Time
	RelayCard []byte
	// HS is set where Relay is the node ID of the relay and not its device ID, as in the record of a
	// member of a space: the handshake key that record names it by. Not kept in a directory.
	HS []byte
	// Offered is the card of such a relay as the record carries it, not verified.
	Offered []byte
}

// MailDirectory remembers the queue each contact announced.
type MailDirectory interface {
	Put(node [32]byte, t MailTarget) error
	Get(node [32]byte) (MailTarget, bool)
	Delete(node [32]byte)
}

// MemMailDirectory is a MailDirectory in memory.
type MemMailDirectory struct {
	mu sync.Mutex
	m  map[[32]byte]MailTarget
	// Max bounds the entries; zero means DefaultMaxMailTargets.
	Max int
}

// DefaultMaxMailTargets is the most queues a directory keeps.
const DefaultMaxMailTargets = 4096

// maxQueueLife is the longest an announced queue may last (services.md 5.2: ttl at most 30 days).
const maxQueueLife = 30 * 24 * time.Hour

// Len is how many targets are kept.
func (d *MemMailDirectory) Len() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.m)
}

// Prune drops the targets that have ended.
func (d *MemMailDirectory) Prune(now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for k, t := range d.m {
		if !now.Before(t.NotAfter) {
			delete(d.m, k)
		}
	}
}

func (d *MemMailDirectory) max() int {
	if d.Max > 0 {
		return d.Max
	}
	return DefaultMaxMailTargets
}

// NewMemMailDirectory returns an empty directory.
func NewMemMailDirectory() *MemMailDirectory {
	return &MemMailDirectory{m: map[[32]byte]MailTarget{}}
}

func (d *MemMailDirectory) Put(node [32]byte, t MailTarget) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	t.RelayCard = append([]byte(nil), t.RelayCard...)
	if _, ok := d.m[node]; !ok {
		for len(d.m) >= d.max() { // the target that ends first goes
			var oldest [32]byte
			var at time.Time
			first := true
			for k, v := range d.m {
				if first || v.NotAfter.Before(at) {
					oldest, at, first = k, v.NotAfter, false
				}
			}
			delete(d.m, oldest)
		}
	}
	d.m[node] = t
	return nil
}

func (d *MemMailDirectory) Get(node [32]byte) (MailTarget, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	t, ok := d.m[node]
	return t, ok
}

func (d *MemMailDirectory) Delete(node [32]byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.m, node)
}

// KVMailDirectory keeps the queues in the store, under blinded keys (security.md 4.8). Each target has
// an entry in a logical index of end times (AD19): it is dropped when it ends, and the oldest goes when
// the directory is full. The counter changes only where an entry that was read and found is deleted.
type KVMailDirectory struct {
	KV  store.KV
	IDs *store.IDs
	// Max bounds the entries; zero means DefaultMaxMailTargets.
	Max int

	mu     sync.Mutex
	loaded bool
	n      int
}

type kvTarget struct {
	Relay     [32]byte `json:"relay"`
	Queue     [16]byte `json:"queue"`
	NotAfter  int64    `json:"not_after"`
	RelayCard []byte   `json:"card,omitempty"`
}

const (
	targetPrefix = "mailtarget:"
	targetIndex  = "mailx:" // mailx:<not_after 8><blinded id hex>
)

func (d *KVMailDirectory) max() int {
	if d.Max > 0 {
		return d.Max
	}
	return DefaultMaxMailTargets
}

func (d *KVMailDirectory) blind(node [32]byte) (string, error) {
	id, err := d.IDs.Blind(store.DomainPeer, node[:])
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}

func indexKey(notAfter int64, id string) []byte {
	return append(binary.BigEndian.AppendUint64([]byte(targetIndex), uint64(notAfter)), id...)
}

// load counts the stored targets once. d.mu is held.
func (d *KVMailDirectory) load() {
	if d.loaded {
		return
	}
	d.loaded = true
	d.n = 0
	var after []byte
	for {
		var (
			page []store.Entry
			err  error
		)
		if after == nil {
			page, err = d.KV.Scan([]byte(targetIndex), store.MaxScanLimit)
		} else {
			page, err = d.KV.ScanFrom([]byte(targetIndex), after, store.MaxScanLimit)
		}
		if err != nil {
			return
		}
		d.n += len(page)
		if len(page) < store.MaxScanLimit {
			return
		}
		after = page[len(page)-1].Key
	}
}

// Len is how many targets are kept.
func (d *KVMailDirectory) Len() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.load()
	return d.n
}

// removeLocked deletes the target with this blinded id if it is found, with its index entry.
func (d *KVMailDirectory) removeLocked(id string) {
	raw, err := d.KV.Get([]byte(targetPrefix + id))
	if err != nil {
		return
	}
	var kt kvTarget
	if json.Unmarshal(raw, &kt) == nil {
		_ = d.KV.Delete(indexKey(kt.NotAfter, id))
	}
	_ = d.KV.Delete([]byte(targetPrefix + id))
	if d.n > 0 {
		d.n--
	}
}

func (d *KVMailDirectory) Put(node [32]byte, t MailTarget) error {
	id, err := d.blind(node)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(kvTarget{t.Relay, t.Queue, t.NotAfter.Unix(), t.RelayCard})
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.load()
	if ok, _ := d.KV.Has([]byte(targetPrefix + id)); ok {
		d.removeLocked(id) // replaced: the old entry and its index go first
	}
	for d.n >= d.max() { // the target that ends first goes
		page, err := d.KV.Scan([]byte(targetIndex), 1)
		if err != nil || len(page) == 0 {
			break
		}
		k := page[0].Key
		before := d.n
		d.removeLocked(string(k[len(targetIndex)+8:]))
		_ = d.KV.Delete(k)
		if d.n == before {
			break // an index entry without a target: gone now
		}
	}
	if err := d.KV.Put([]byte(targetPrefix+id), raw); err != nil {
		return err
	}
	if err := d.KV.Put(indexKey(t.NotAfter.Unix(), id), nil); err != nil {
		return err
	}
	d.n++
	return nil
}

func (d *KVMailDirectory) Get(node [32]byte) (MailTarget, bool) {
	id, err := d.blind(node)
	if err != nil {
		return MailTarget{}, false
	}
	raw, err := d.KV.Get([]byte(targetPrefix + id))
	if err != nil {
		return MailTarget{}, false
	}
	var kt kvTarget
	if json.Unmarshal(raw, &kt) != nil {
		return MailTarget{}, false
	}
	return MailTarget{Relay: kt.Relay, Queue: kt.Queue, NotAfter: time.Unix(kt.NotAfter, 0), RelayCard: kt.RelayCard}, true
}

func (d *KVMailDirectory) Delete(node [32]byte) {
	id, err := d.blind(node)
	if err != nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.load()
	d.removeLocked(id)
}

// Prune drops the targets that have ended.
func (d *KVMailDirectory) Prune(now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.load()
	for {
		page, err := d.KV.Scan([]byte(targetIndex), 64)
		if err != nil || len(page) == 0 {
			return
		}
		for _, e := range page {
			k := e.Key
			if len(k) <= len(targetIndex)+8 {
				_ = d.KV.Delete(k)
				continue
			}
			if int64(binary.BigEndian.Uint64(k[len(targetIndex):len(targetIndex)+8])) > now.Unix() {
				return
			}
			d.removeLocked(string(k[len(targetIndex)+8:]))
			_ = d.KV.Delete(k)
		}
	}
}

// ErrNoMailbox is a contact whose queue is not known (or ended): the message waits.
var ErrNoMailbox = errors.New("chat: no mailbox queue of the contact")

var (
	// ErrAnchorUnknown is a mailbox relay whose handshake key is not known here.
	ErrAnchorUnknown = errors.New("chat: the key of the mailbox relay is not known")
	// ErrSingleHopHeld is a deposit no forwarding relay took, kept for another attempt through one
	// before the relay of the queue takes it itself.
	ErrSingleHopHeld = errors.New("chat: single-hop-mail: waiting for a forwarding relay")
	// ErrNoRelays is a deposit with no forwarding relay to hand it to.
	ErrNoRelays = errors.New("chat: no forwarding relay")
	// ErrRelayDial is a forwarding relay that was not reached, or that did not reach the mailbox relay.
	ErrRelayDial = errors.New("chat: relay unreachable")
)

// Depositor puts a blob into a queue through a forwarding relay; *mailbox.Sender satisfies it.
type Depositor interface {
	Deposit(ctx context.Context, via [32]byte, t mailbox.Target, blob []byte) (uint32, error)
}

// MailboxMail is the chat Mail over mailbox/2 (services.md 5.3): the envelope goes to the queue the
// contact announced, through the first forwarding relay that takes it.
type MailboxMail struct {
	Sender Depositor
	Dir    MailDirectory
	// Via lists the forwarding relays to try, in order.
	Via func() [][32]byte
	// HS returns the handshake key of the mailbox relay, from its card or the relay card given.
	HS func(relay [32]byte, card []byte) ([]byte, error)
	// Named returns the device ID and the card of the relay of this node ID and handshake key, when
	// its card is held; nil: nothing is.
	Named func(node [32]byte, hs, offered []byte) (device [32]byte, card []byte, ok bool)
	Now   func() time.Time
	// Prefer orders the relays that may forward to the relay m (card: its card, if given), the best
	// first, and may drop some; nil: as listed.
	Prefer func(m [32]byte, card []byte, via [][32]byte) [][32]byte
	// SingleHop is told that an envelope was stored by m with no relay in between.
	SingleHop func(m [32]byte)
	// Unnamed takes the deposits whose writer the relay of the queue must not learn at all: those into
	// an admission queue. taken false: the envelope goes the usual way.
	Unnamed func(ctx context.Context, t MailTarget, envelope []byte) (status uint32, taken bool, err error)

	mu   sync.Mutex
	held map[holdKey]*heldHop // the letters no forwarding relay takes
}

// Deposit hands the envelope for node to its mailbox queue. A queue that ended or that M does not
// know any more is forgotten (ErrNoMailbox: the message waits for a new announcement); a full or
// refusing queue is an error and stays.
func (m *MailboxMail) Deposit(ctx context.Context, node [32]byte, envelope []byte) error {
	t, ok := m.Dir.Get(node)
	if !ok {
		return ErrNoMailbox
	}
	err := m.DepositTo(ctx, t, envelope)
	if errors.Is(err, ErrNoQueue) {
		m.Dir.Delete(node)
		return fmt.Errorf("%w: %w", ErrNoMailbox, err)
	}
	return err
}

// DepositTo hands the envelope to the queue t. A queue that ended or that its relay does not know is
// ErrNoQueue, one that takes no more for now is ErrQueueFull.
func (m *MailboxMail) DepositTo(ctx context.Context, t MailTarget, envelope []byte) error {
	if !m.Now().Before(t.NotAfter) {
		return ErrNoQueue
	}
	if len(envelope) > chatpb.MaxEnvelope {
		return mailbox.ErrTooLarge
	}
	if len(t.HS) > 0 && m.Named != nil {
		// a deposit is forwarded to a device
		if device, card, ok := m.Named(t.Relay, t.HS, t.Offered); ok {
			t.Relay, t.RelayCard = device, card
		}
	}
	if m.Unnamed != nil {
		if st, taken, err := m.Unnamed(ctx, t, envelope); taken {
			return unnamedAnswer(st, err)
		}
	}
	hs, err := m.HS(t.Relay, t.RelayCard)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrAnchorUnknown, err)
	}
	via := m.Via()
	if len(via) == 0 {
		return ErrNoRelays
	}
	// The relay of the queue does not forward while another can (services.md 5.3): it would learn
	// who writes.
	others := slices.DeleteFunc(slices.Clone(via), func(v [32]byte) bool { return v == t.Relay })
	if len(others) > 0 && m.Prefer != nil {
		others = m.Prefer(t.Relay, t.RelayCard, others)
	}
	forwarded := len(others) > 0
	key, known := holdKey{t.Relay, sha256.Sum256(envelope)}, slices.Clone(others)
	if forwarded {
		others, forwarded = m.afterHold(key, others)
	}
	if !forwarded {
		others = [][32]byte{t.Relay}
	}
	via = others
	type answer struct {
		st  uint32
		err error
		via [32]byte
	}
	hctx, stop := context.WithCancel(ctx)
	defer stop()
	answers := make(chan answer, len(via)+1)
	launch := func(v [32]byte) {
		go func() {
			to := mailbox.Target{Relay: t.Relay, HS: hs, Queue: t.Queue[:], RelayCard: t.RelayCard}
			st, err := m.Sender.Deposit(hctx, v, to, envelope)
			if err == nil && st == mailbox.StatusPowRequired { // a public queue: that of a contact link
				to.Public, to.PowBits = true, mailbox.DefaultPowBits
				st, err = m.Sender.Deposit(hctx, v, to, envelope)
			}
			answers <- answer{st, err, v}
		}()
	}
	// One relay is asked first; the next one is asked beside it when it has not answered in
	// DepositHedge (a relay that cannot reach the mailbox relay refuses only after 15 s) or has
	// refused. After a refusal one more relay is tried, and no more.
	last := ErrNoRelays
	next, pending, afterRefusal := 1, 1, 0
	refused := false
	launch(via[0])
	hedge := time.NewTimer(DepositHedge)
	defer hedge.Stop()
	more := func() {
		if next < len(via) && (!refused || afterRefusal < 1) {
			if refused {
				afterRefusal++
			}
			launch(via[next])
			next++
			pending++
		}
	}
	for pending > 0 {
		select {
		case <-hedge.C:
			more()
			hedge.Reset(DepositHedge)
		case a := <-answers:
			pending--
			if a.err != nil {
				last = named(a.err)
				more()
				continue
			}
			switch a.st {
			case mailbox.StatusStored:
				m.release(key)
				if a.via == t.Relay && m.SingleHop != nil {
					m.SingleHop(t.Relay)
				}
				return nil
			case mailbox.StatusUnknownQueue:
				return fmt.Errorf("%w: %w", ErrNoQueue, mailbox.ErrUnknownQueue)
			case mailbox.StatusFull:
				return ErrQueueFull
			case mailbox.StatusTooLarge:
				return mailbox.ErrTooLarge
			case mailbox.StatusRefused: // the next relay was silent to F, or F takes no more from us
				last = mailbox.ErrRefused
				refused = true
				more()
			case mailbox.StatusPowRequired:
				return mailbox.ErrPowInvalid
			case mailbox.StatusRelayUnreachable:
				last = fmt.Errorf("%w through %x: %w", ErrRelayDial, a.via[:4], errRelayStatus)
				more()
			default:
				return fmt.Errorf("chat: the mailbox answered %d", a.st)
			}
		}
	}
	if !forwarded {
		return last
	}
	m.hold(key, known, via[:next])
	return fmt.Errorf("%w: %w", ErrSingleHopHeld, last)
}

// unnamedAnswer is what a deposit made under a one-time identity came to.
func unnamedAnswer(st uint32, err error) error {
	switch {
	case err != nil:
		return fmt.Errorf("%w: %w", ErrRelayDial, err)
	case st == mailbox.StatusStored:
		return nil
	case st == mailbox.StatusUnknownQueue:
		return fmt.Errorf("%w: %w", ErrNoQueue, mailbox.ErrUnknownQueue)
	case st == mailbox.StatusFull:
		return ErrQueueFull
	case st == mailbox.StatusTooLarge:
		return mailbox.ErrTooLarge
	case st == mailbox.StatusPowRequired:
		return mailbox.ErrPowInvalid
	}
	return fmt.Errorf("chat: the mailbox answered %d", st)
}

// holdGap ends a wait nothing was retried in: a waiting letter is tried about once a minute, and the
// time before the single hop is a time of retries.
const holdGap = 3 * time.Minute

// holdKey is one letter on its way to one relay of a queue.
type holdKey struct {
	relay, envelope [32]byte
}

// heldHop is the current run of failures of the forwarding relays for a letter.
type heldHop struct {
	since, last  time.Time
	known, tried map[[32]byte]bool // the forwarders seen in it, and those asked
}

// afterHold orders the forwarders for a letter, those not tried first; one not seen before starts the
// wait over. It says false when the wait has lasted and none is left to try: the relay of the queue
// then takes the letter itself, and if it does not, the wait starts over.
func (m *MailboxMail) afterHold(key holdKey, others [][32]byte) ([][32]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.Now()
	h := m.held[key]
	if h != nil && now.Sub(h.last) > holdGap {
		delete(m.held, key)
		h = nil
	}
	if h == nil {
		return others, true
	}
	for _, v := range others {
		if !h.known[v] {
			h.known[v], h.since = true, now
		}
	}
	rank := func(v [32]byte) int {
		if h.tried[v] {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(others, func(a, b [32]byte) int { return rank(a) - rank(b) })
	if now.Sub(h.since) >= SingleHopAfter && rank(others[0]) == 1 {
		delete(m.held, key)
		return nil, false
	}
	return others, true
}

func (m *MailboxMail) hold(key holdKey, known, tried [][32]byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.Now()
	h := m.held[key]
	if h == nil {
		if m.held == nil {
			m.held = map[holdKey]*heldHop{}
		}
		for k, old := range m.held { // letters nothing tries any more
			if now.Sub(old.last) > holdGap {
				delete(m.held, k)
			}
		}
		h = &heldHop{since: now, known: map[[32]byte]bool{}, tried: map[[32]byte]bool{}}
		m.held[key] = h
	}
	h.last = now
	for _, v := range known {
		h.known[v] = true
	}
	for _, v := range tried {
		h.tried[v] = true
	}
}

func (m *MailboxMail) release(key holdKey) {
	m.mu.Lock()
	delete(m.held, key)
	m.mu.Unlock()
}

// named gives the error of a deposit through F the name of what it says, so that the journal and the
// reason of a letter tell the refusals apart: an ERROR frame by its code, and anything else but a
// silence or an end of our own time as a relay that was not reached.
func named(err error) error {
	var re *mailbox.RemoteError
	if !errors.As(err, &re) {
		if errors.Is(err, mailbox.ErrNoAnswer) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return fmt.Errorf("%w: %w", ErrRelayDial, err)
	}
	switch re.Code {
	case mailbox.CodePowInvalid:
		return fmt.Errorf("%w: %w", mailbox.ErrPowInvalid, err)
	case uint32(frame.CodeOverloaded):
		return fmt.Errorf("%w: %w", ErrQueueFull, err)
	}
	return fmt.Errorf("%w: %w", mailbox.ErrRefused, err)
}

// SingleHopAfter is how long a letter that no forwarding relay takes waits before the relay of its
// queue takes it.
const SingleHopAfter = 10 * time.Minute
