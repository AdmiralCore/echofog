package objects

import (
	"bytes"
	"errors"
	"slices"
	"sort"
	"sync"
	"time"
)

// CardBook keeps verified cards by the rules of objects.md §3.2: per (device ID, scope, invite_id)
// only the card with the highest seq (equivocation: the smaller object_id), never merging fields;
// and per account only the newest device list. It does not bind handshake keys: hs↔device binding
// comes only from a completed handshake (handshake.md §7, session.KeyBindings), never from a card.
type CardBook struct {
	mu          sync.Mutex
	cards       map[cardSlot]*Card
	lists       map[[32]byte]*DeviceList // node ID → newest device list
	gone        map[[32]byte]map[string]bool
	seen        map[[32]byte]uint64 // node ID → highest number of a list offered
	misbehaving map[[32]byte]bool   // signer IDs seen equivocating
	now         func() time.Time    // the clock of the expiry check of cards (time.Now by default)
}

type cardSlot struct {
	device [32]byte
	scope  Scope
	invite string
}

// AddResult says what CardBook.Add did with a card.
type AddResult int

const (
	CardAdded    AddResult = iota // first card of its slot
	CardReplaced                  // newer than the stored card
	CardIgnored                   // older than, or identical to, the stored card
)

var (
	// ErrHsKeyBound is kept for the session layer, which rejects a card whose handshake key a
	// completed handshake already bound to another device. CardBook.Add never returns it: a card
	// is not proof of owning an hs key (handshake.md §7).
	ErrHsKeyBound = errors.New("objects: handshake key bound to another device")
	// ErrDeviceRemoved reports a card of a device missing from its account's newest device list.
	ErrDeviceRemoved = errors.New("objects: device not in the account's current device list")
	// ErrEquivocation reports two different objects with the same (signer, label, seq).
	ErrEquivocation = errors.New("objects: equivocation")
)

// NewCardBook returns an empty card book that reads the time from time.Now.
func NewCardBook() *CardBook { return NewCardBookAt(time.Now) }

// NewCardBookAt returns an empty card book with a clock. Get, Latest and LatestCards do not return a card that
// is expired by the rule of Verify (not_after past by more than ClockSkew at that time).
func NewCardBookAt(now func() time.Time) *CardBook {
	if now == nil {
		now = time.Now
	}
	return &CardBook{
		now:         now,
		cards:       make(map[cardSlot]*Card),
		lists:       make(map[[32]byte]*DeviceList),
		gone:        make(map[[32]byte]map[string]bool),
		seen:        make(map[[32]byte]uint64),
		misbehaving: make(map[[32]byte]bool),
	}
}

// Add stores a verified card. With ErrEquivocation the result still says which card was kept.
func (b *CardBook) Add(c *Card) (AddResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	// a list that may not replace the one held changes nothing: the card is judged by the one held
	equivocated := errors.Is(b.takeLocked(c.Devices), ErrEquivocation)
	dl := b.lists[c.NodeID]
	if dl == nil {
		return CardIgnored, ErrDeviceRemoved
	}
	if !dl.Contains(c.DeviceKey) {
		return CardIgnored, ErrDeviceRemoved
	}

	slot := cardSlot{c.DeviceID, c.Scope, string(c.Body.GetInviteId())}
	old := b.cards[slot]
	res := CardAdded
	if old != nil {
		if Equivocation(old.Env, c.Env) {
			equivocated = true
			b.misbehaving[c.DeviceID] = true
		}
		if Prefer(old.Env, c.Env) != c.Env || old.Env.ID() == c.Env.ID() {
			res = CardIgnored
		} else {
			res = CardReplaced
		}
	}
	if res != CardIgnored {
		b.cards[slot] = c
	}
	if equivocated {
		return res, ErrEquivocation
	}
	return res, nil
}

// Get returns the stored card of a slot, or nil. A card of a device that the account's newest
// device list no longer lists is not returned.
func (b *CardBook) Get(deviceID [32]byte, scope Scope, inviteID []byte) *Card {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.live(b.cards[cardSlot{deviceID, scope, string(inviteID)}])
}

// Latest returns the device's most recent card of any scope (the one to dial with), or nil.
func (b *CardBook) Latest(deviceID [32]byte) *Card {
	b.mu.Lock()
	defer b.mu.Unlock()
	var best *Card
	for s, c := range b.cards {
		if s.device == deviceID && b.live(c) != nil && (best == nil || c.Env.Seq > best.Env.Seq) {
			best = c
		}
	}
	return best
}

func (b *CardBook) live(c *Card) *Card {
	if c == nil {
		return nil
	}
	if dl := b.lists[c.NodeID]; dl != nil && !dl.Contains(c.DeviceKey) {
		return nil
	}
	// the expiry rule of Verify: a card is dialled only while it would still verify (not_after past by less than ClockSkew)
	if t := b.now().Unix(); t > 0 && c.Env.NotAfter <= uint64(t) && uint64(t)-c.Env.NotAfter >= ClockSkew {
		return nil
	}
	return c
}

// LatestCards returns the newest live card of every device, newest first. A card of a device the
// account's newest device list no longer lists is skipped. It is a read-only view for callers that
// need the whole book (the connection keeper), not a lookup of one device.
func (b *CardBook) LatestCards() []*Card {
	b.mu.Lock()
	defer b.mu.Unlock()
	best := make(map[[32]byte]*Card)
	for _, c := range b.cards {
		if b.live(c) == nil {
			continue
		}
		if old := best[c.DeviceID]; old == nil || c.Env.Seq > old.Env.Seq {
			best[c.DeviceID] = c
		}
	}
	out := make([]*Card, 0, len(best))
	for _, c := range best {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Env.Seq != out[j].Env.Seq {
			return out[i].Env.Seq > out[j].Env.Seq
		}
		return string(out[i].DeviceID[:]) < string(out[j].DeviceID[:])
	})
	return out
}

// DeviceList returns the newest device list of an account, or nil.
func (b *CardBook) DeviceList(nodeID [32]byte) *DeviceList {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lists[nodeID]
}

// SeenSeq is the highest number of a verified list of the account that was offered, taken or not: the device that signs
// the next one goes above it.
func (b *CardBook) SeenSeq(nodeID [32]byte) uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.seen[nodeID]
}

// maxGone bounds the removals remembered of one account: an account has at most 63 devices in its life.
const maxGone = 256

// AddDeviceList stores a verified device list if it may replace the stored one (Follows); one that may not is
// ErrListRefused, an older one is ignored.
func (b *CardBook) AddDeviceList(dl *DeviceList) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.takeLocked(dl)
}

func (b *CardBook) takeLocked(dl *DeviceList) error {
	b.seen[dl.NodeID] = max(b.seen[dl.NodeID], dl.Env.Seq)
	old := b.lists[dl.NodeID]
	if old != nil {
		// two lists of one number are one signer saying two things, unless a takeover lies between them
		if Equivocation(old.Env, dl.Env) && (old.By() == nil || dl.ResetSeq() == old.ResetSeq()) {
			b.misbehaving[dl.NodeID] = true
			if old.By() == nil && dl.By() == nil {
				b.lists[dl.NodeID] = deviceListOf(Prefer(old.Env, dl.Env), old, dl)
			}
			return ErrEquivocation
		}
		firstSigned := old.By() == nil && dl.By() != nil
		// an older list is ignored; one numbered higher that comes from before a takeover goes on and is refused
		if old.Env.ID() == dl.Env.ID() || !firstSigned && !dl.Newer(old) && dl.Env.Seq <= old.Env.Seq {
			return nil
		}
	}
	if err := dl.Follows(old, b.gone[dl.NodeID]); err != nil {
		return err
	}
	b.lists[dl.NodeID] = dl
	b.removedLocked(dl.NodeID, dl.Revoked())
	if old != nil && old.By() != nil && dl.ResetSeq() > old.ResetSeq() {
		b.removedLocked(dl.NodeID, leftOut(old, dl))
	}
	return nil
}

func (b *CardBook) removedLocked(nodeID [32]byte, keys [][]byte) {
	for _, k := range keys {
		g := b.gone[nodeID]
		if g == nil {
			g = map[string]bool{}
			b.gone[nodeID] = g
		}
		if len(g) < maxGone {
			g[string(k)] = true
		}
	}
}

// Removed returns every device key an accepted list of the account removed, in order.
func (b *CardBook) Removed(nodeID [32]byte) [][]byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out [][]byte
	for k := range b.gone[nodeID] {
		out = append(out, []byte(k))
	}
	slices.SortFunc(out, bytes.Compare)
	return out
}

// Restore puts back what a persistent book wrote down: the accepted list (nil: none) and the removals. Nothing is
// judged again, the list was accepted when it arrived.
func (b *CardBook) Restore(nodeID [32]byte, dl *DeviceList, removed [][]byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if dl != nil && dl.NodeID == nodeID {
		b.lists[nodeID] = dl
		b.removedLocked(nodeID, dl.Revoked())
	}
	b.removedLocked(nodeID, removed)
}

func deviceListOf(e *Envelope, a, b *DeviceList) *DeviceList {
	if e == a.Env {
		return a
	}
	return b
}

// Misbehaving reports whether a signer (device or account ID) was seen equivocating.
func (b *CardBook) Misbehaving(signerID [32]byte) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.misbehaving[signerID]
}

// MisbehavingIDs returns the signers seen equivocating, in no particular order. A persistent
// card book stores the markers and restores them with MarkMisbehaving.
func (b *CardBook) MisbehavingIDs() [][32]byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	ids := make([][32]byte, 0, len(b.misbehaving))
	for id := range b.misbehaving {
		ids = append(ids, id)
	}
	return ids
}

// MarkMisbehaving records a signer as having equivocated. It exists for restoring a persisted
// card book: the marker cannot be derived from the surviving cards alone.
func (b *CardBook) MarkMisbehaving(signerID [32]byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.misbehaving[signerID] = true
}
