package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// Record type bytes of the persistent card book. The keys are local; the values are the exact
// signed envelopes, so a restart re-verifies them instead of trusting the disk.
const (
	cardRecordType  byte = 'c' // 'c' ‖ device ID(32) ‖ scope(1) ‖ invite_id
	listRecordType  byte = 'l' // 'l' ‖ node ID(32)
	badRecordType   byte = 'b' // 'b' ‖ signer ID(32)
	goneRecordType  byte = 'g' // 'g' ‖ node ID(32): the removed device keys, JSON
	cardRecordFixed      = 1 + 32 + 1
)

func cardRecord(c *objects.Card) []byte {
	invite := c.Body.GetInviteId()
	out := make([]byte, 0, cardRecordFixed+len(invite))
	out = append(out, cardRecordType)
	out = append(out, c.DeviceID[:]...)
	out = append(out, byte(c.Scope))
	return append(out, invite...)
}

func listRecord(nodeID [32]byte) []byte {
	return append([]byte{listRecordType}, nodeID[:]...)
}

func badRecord(signerID [32]byte) []byte {
	return append([]byte{badRecordType}, signerID[:]...)
}

// CardBook is objects.CardBook with every accepted object written to the store (AD13): cards
// arrive on CARD_UPDATE and in handshakes, and their seq must not be forgotten across a
// restart. A damaged or expired record is skipped on load, never trusted.
type CardBook struct {
	mu          sync.Mutex
	onNewDevice func(nodeID [32]byte)
	book        *objects.CardBook
	kv          store.KV

	// the ceiling and its bookkeeping (cards_cap.go)
	maxCards int
	protect  func(node [32]byte) bool
	touched  map[string]uint64 // card record key -> when it was added or used last
	tick     uint64
	now      func() time.Time

	onList func(account [32]byte) // revoked.go
}

// OpenCardBook opens the card book over a store namespace and restores cards, device lists and
// the misbehaving markers. kv is required: the handshake memory S15 is not complete without
// persistence.
func OpenCardBook(kv store.KV) (*CardBook, error) { return OpenCardBookAt(kv, time.Now) }

// OpenCardBookAt is OpenCardBook with a clock: the expiry of cards (on load and on every read) is judged by it.
func OpenCardBookAt(kv store.KV, now func() time.Time) (*CardBook, error) {
	if kv == nil {
		return nil, fmt.Errorf("%w: no KV for the card book", ErrConfig)
	}
	if now == nil {
		now = time.Now
	}
	b := &CardBook{book: objects.NewCardBookAt(now), kv: kv, touched: map[string]uint64{}, now: now}
	if err := b.load(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	b.enforceLocked(nil)
	b.mu.Unlock()
	return b, nil
}

// load replays the store through the normal verification rules. A record that no longer
// verifies (expired, damaged, written by another build) is dropped from memory; the store
// keeps it until the next write replaces it.
func (b *CardBook) load() error {
	now := b.now()

	// what was accepted is kept whatever its term says now
	lists, err := b.scan(listRecordType)
	if err != nil {
		return err
	}
	for _, e := range lists {
		if dl, err := objects.VerifyKeptDeviceList(e.Value); err == nil {
			b.book.Restore(dl.NodeID, dl, nil)
		}
	}
	gone, err := b.scan(goneRecordType)
	if err != nil {
		return err
	}
	for _, e := range gone {
		var removed [][]byte
		if len(e.Key) != 1+32 || json.Unmarshal(e.Value, &removed) != nil {
			continue
		}
		id := [32]byte(e.Key[1:])
		b.book.Restore(id, nil, removed)
	}

	cards, err := b.scan(cardRecordType)
	if err != nil {
		return err
	}
	for _, e := range cards {
		c, err := objects.VerifyCard(e.Value, now)
		if err != nil {
			continue
		}
		if _, err := b.book.Add(c); err == nil {
			b.touchLocked(c)
		}
	}

	bad, err := b.scan(badRecordType)
	if err != nil {
		return err
	}
	for _, e := range bad {
		if len(e.Key) != 1+32 {
			continue
		}
		var id [32]byte
		copy(id[:], e.Key[1:])
		b.book.MarkMisbehaving(id)
	}
	return nil
}

func (b *CardBook) scan(typ byte) ([]store.Entry, error) {
	var out []store.Entry
	var start []byte
	for {
		entries, err := b.kv.ScanFrom([]byte{typ}, start, store.MaxScanLimit)
		if err != nil {
			return nil, err
		}
		out = append(out, entries...)
		if len(entries) < store.MaxScanLimit {
			return out, nil
		}
		start = entries[len(entries)-1].Key
	}
}

// Add applies the objects.md §3.2 rules and persists what the book keeps. Equivocation is
// returned (the caller may act on it) but the preferred card and the misbehaving marker stay.
func (b *CardBook) Add(c *objects.Card) (objects.AddResult, error) {
	if b == nil || c == nil || c.Env == nil {
		return objects.CardIgnored, fmt.Errorf("%w: no card", ErrConfig)
	}
	defer b.listTaken(c.NodeID) // after the lock is released
	tell := func() {}
	defer func() { tell() }() // after the lock is let go
	b.mu.Lock()
	defer b.mu.Unlock()

	before := b.book.DeviceList(c.NodeID)
	res, err := b.book.Add(c)
	tell = b.gainedLocked(c.NodeID, before)
	if perr := b.persistListLocked(c.NodeID, before); perr != nil {
		return res, perr
	}
	if err != nil && !errors.Is(err, objects.ErrEquivocation) {
		return res, err
	}
	if res != objects.CardIgnored {
		if perr := b.kv.Put(cardRecord(c), c.Env.Raw); perr != nil {
			return res, perr
		}
		b.touchLocked(c)
		b.enforceLocked(c)
	}
	if err != nil {
		b.persistMisbehavingLocked()
	}
	return res, err
}

// AddDeviceList applies and persists a device list.
func (b *CardBook) AddDeviceList(dl *objects.DeviceList) error {
	if b == nil || dl == nil || dl.Env == nil {
		return fmt.Errorf("%w: no device list", ErrConfig)
	}
	defer b.listTaken(dl.NodeID) // after the lock is released
	tell := func() {}
	defer func() { tell() }() // after the lock is let go
	b.mu.Lock()
	defer b.mu.Unlock()

	before := b.book.DeviceList(dl.NodeID)
	err := b.book.AddDeviceList(dl)
	tell = b.gainedLocked(dl.NodeID, before)
	if err != nil && !errors.Is(err, objects.ErrEquivocation) {
		return err
	}
	if perr := b.persistListLocked(dl.NodeID, before); perr != nil {
		return perr
	}
	if err != nil {
		b.persistMisbehavingLocked()
	}
	return err
}

// persistListLocked writes the list of the account and its removals down if the list is not the one held before.
func (b *CardBook) persistListLocked(nodeID [32]byte, before *objects.DeviceList) error {
	kept := b.book.DeviceList(nodeID)
	if kept == nil || kept == before {
		return nil
	}
	if err := b.kv.Put(listRecord(nodeID), kept.Env.Raw); err != nil {
		return err
	}
	removed := b.book.Removed(nodeID)
	if len(removed) == 0 {
		return nil
	}
	raw, err := json.Marshal(removed)
	if err != nil {
		return err
	}
	return b.kv.Put(append([]byte{goneRecordType}, nodeID[:]...), raw)
}

// OnNewDevice sets who is told that an account's device list gained a device. The first list of an account and a
// renewal of the same devices tell nothing.
func (b *CardBook) OnNewDevice(fn func(nodeID [32]byte)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.onNewDevice = fn
}

// gainedLocked is what to call, outside the lock, once the list of nodeID is no longer before.
func (b *CardBook) gainedLocked(nodeID [32]byte, before *objects.DeviceList) func() {
	fn, now := b.onNewDevice, b.book.DeviceList(nodeID)
	if fn == nil || before == nil || now == nil || now == before || !now.HasDeviceBeyond(before) {
		return func() {}
	}
	return func() { fn(nodeID) }
}

func (b *CardBook) persistMisbehavingLocked() {
	for _, id := range b.book.MisbehavingIDs() {
		_ = b.kv.Put(badRecord(id), nil)
	}
}

// Get returns the stored card of a slot, or nil.
func (b *CardBook) Get(deviceID [32]byte, scope objects.Scope, inviteID []byte) *objects.Card {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.book.Get(deviceID, scope, inviteID)
	if c != nil {
		b.touchLocked(c)
	}
	return c
}

// Latest returns the device's newest card of any scope, or nil.
func (b *CardBook) Latest(deviceID [32]byte) *objects.Card {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.book.Latest(deviceID)
	if c != nil {
		b.touchLocked(c)
	}
	return c
}

// LatestCards returns the newest live card of every device, newest first. It is the read-only view
// the connection keeper uses to redial the peers the node already reached.
func (b *CardBook) LatestCards(limit int) []*objects.Card {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	cards := b.book.LatestCards()
	if limit > 0 && len(cards) > limit {
		cards = cards[:limit]
	}
	return cards
}

// DeviceList returns the newest device list of an account, or nil.
func (b *CardBook) DeviceList(nodeID [32]byte) *objects.DeviceList {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.book.DeviceList(nodeID)
}

// SeenSeq is the highest number of a list of the account offered to the book, taken or not.
func (b *CardBook) SeenSeq(nodeID [32]byte) uint64 {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.book.SeenSeq(nodeID)
}

// Misbehaving reports whether a signer was seen equivocating.
func (b *CardBook) Misbehaving(signerID [32]byte) bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.book.Misbehaving(signerID)
}

// ControlConfig wires the session layer's control-frame handling.
type ControlConfig struct {
	// Cards is the card book that receives CARD_UPDATE (objects.md §3.6).
	Cards *CardBook
	// Abuse counts a validly signed card that claims another device (optional).
	Abuse *AbuseLog
	// Clock checks card lifetimes; nil is the system clock.
	Clock carrier.Clock
	// OnCard is called after every CARD_UPDATE that verified, with the book's result. The
	// runtime uses it to refresh the card it serves to services.
	OnCard func(*objects.Card, objects.AddResult, error)
	// Observer receives OBSERVED_ADDR frames and the address of HsResp.observed (wire.md §7.2).
	// Nil drops them.
	Observer *Observer
	// OnPunch receives PUNCH_OFFER and PUNCH_SYNC with the session they arrived on (T6.2). Nil drops
	// them.
	OnPunch func(*mux.Session, frame.Frame)
	// OnGrant receives PASS_GRANT with the session it arrived on (drafts/reach-card.md §4). Nil
	// drops it.
	OnGrant func(*mux.Session, frame.Frame)
	// OnDgramAttach receives DGRAM_ATTACH with the session it arrived on (services.md §6.2). Nil drops it.
	OnDgramAttach func(*mux.Session, frame.Frame)
	// Log is told when pushed cards are dropped. Nil is silent.
	Log *slog.Logger
}

// observed feeds one OBSERVED_ADDR payload or HsResp.observed value to the Observer.
func (c *Control) observed(src controlSource, payload []byte) {
	if c.cfg.Observer == nil {
		return
	}
	ap, ok := ParseObserved(payload)
	if !ok {
		return
	}
	c.cfg.Observer.Observe(Observation{Peer: src.peer, PeerAddr: src.remote, Reported: ap, Socket: src.socket})
}

// Control handles session control frames that belong to this layer. One Control may be shared
// by every session of a node; the authenticated peer is passed with each frame.
type Control struct {
	cfg    ControlConfig
	verify func([]byte, time.Time) (*objects.Card, error)
}

// NewControl returns a CARD_UPDATE handler. A nil Cards book makes it a no-op (CARD_UPDATE is
// still accepted on the wire when the feature was negotiated).
func NewControl(cfg ControlConfig) *Control {
	return &Control{cfg: cfg, verify: objects.VerifyCard}
}

// controlSource says who sent a control frame and over what: the authenticated device, the
// peer's network address and the local socket. Peer address and socket stay empty on a relayed
// path, where they describe the relay and not the peer.
type controlSource struct {
	peer   [32]byte
	remote netip.Addr
	socket string
	// sess is the mux session the frame arrived on; it is set right after the session exists, a frame
	// that beats it is dropped (PUNCH frames are retried by their sender).
	sess *atomic.Pointer[mux.Session]
	// cards limits the CARD_UPDATE frames of this session.
	cards *cardGate
}

// newControlSource is the state of one session's control frames.
func newControlSource(peer [32]byte) controlSource {
	return controlSource{peer: peer, cards: new(cardGate)}
}

func (c *Control) handle(src controlSource, f frame.Frame) {
	if c == nil {
		return
	}
	if f.Type == frame.TypeObservedAddr {
		c.observed(src, f.Payload)
		return
	}
	if f.Type == frame.TypePunchOffer || f.Type == frame.TypePunchSync {
		if c.cfg.OnPunch != nil && src.sess != nil {
			if s := src.sess.Load(); s != nil {
				c.cfg.OnPunch(s, f)
			}
		}
		return
	}
	if f.Type == frame.TypeDgramAttach {
		if c.cfg.OnDgramAttach != nil && src.sess != nil {
			if s := src.sess.Load(); s != nil {
				c.cfg.OnDgramAttach(s, f)
			}
		}
		return
	}
	if f.Type == frame.TypePassGrant {
		if c.cfg.OnGrant != nil && src.sess != nil {
			if s := src.sess.Load(); s != nil {
				c.cfg.OnGrant(s, f)
			}
		}
		return
	}
	peer := src.peer
	if c.cfg.Cards == nil || f.Type != frame.TypeCardUpdate {
		return
	}
	now := clockOr(c.cfg.Clock).Now()
	if ok, tell := src.cards.take(now); !ok {
		if tell && c.cfg.Log != nil {
			c.cfg.Log.Info("session: card updates over the limit are dropped", "burst", cardUpdateBurst, "every", cardUpdateEvery)
		}
		return
	}
	card, err := c.verify(f.Payload, now)
	if err != nil {
		// A forged or damaged card proves nothing about its sender and is not counted as
		// abuse; the session stays up (objects.md §3.6 says only that the update is applied
		// by the normal rules).
		return
	}
	if card.DeviceID != peer {
		// Only a card of the authenticated device itself is a valid update. A validly signed
		// card of another device is misbehaviour of the sender.
		if c.cfg.Abuse != nil {
			_ = c.cfg.Abuse.Report(peer)
		}
		return
	}
	res, err := c.cfg.Cards.Add(card)
	if errors.Is(err, objects.ErrHsKeyBound) && c.cfg.Abuse != nil {
		// A signed card that tries to take an hs key another device owns is abuse (handshake
		// §7, S15).
		_ = c.cfg.Abuse.Report(peer)
	}
	if c.cfg.OnCard != nil {
		c.cfg.OnCard(card, res, err)
	}
}

// PushCard sends a newer card of this identity on the control stream (objects.md §3.6). It
// fails with mux.ErrFeatureNotSelected when card-push was not negotiated.
func (e *Established) PushCard(envelope []byte) error {
	if e == nil || e.Session == nil {
		return fmt.Errorf("%w: no session", ErrConfig)
	}
	return e.Session.SendControl(frame.TypeCardUpdate, 0, envelope)
}

// GoAway sends GOAWAY and waits for the session to drain: no new streams, and the session ends
// when the streams of both sides have ended or after the drain time (15 s, wire.md §7.3).
func (e *Established) GoAway(ctx context.Context, code uint64, reason string, retryAfter uint32) error {
	if e == nil || e.Session == nil {
		return fmt.Errorf("%w: no session", ErrConfig)
	}
	if err := e.Session.GoAway(code, reason, retryAfter); err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-e.Session.Done():
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
