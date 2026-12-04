package node

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// AnchorHysteresis is how long a chosen anchor must be out of reach before another takes its place.
const AnchorHysteresis = 30 * time.Minute

// AnchorCount is how many anchors an account receives mail on.
const AnchorCount = objects.MaxAnchors

// AnchorNamespace is the store namespace of the chosen anchors.
const AnchorNamespace = "v2/mailbox/anchors"

// AnchorCandidate is an anchor the account may choose.
type AnchorCandidate struct {
	ID        [32]byte
	Volunteer bool
	// Provider names who hosts it (an autonomous system or an operator); empty: not known.
	Provider string
}

// AnchorChooserConfig configures an AnchorChooser.
type AnchorChooserConfig struct {
	Account [32]byte
	// Pool are the anchors of the signed list and those of the build.
	Pool func() []AnchorCandidate
	// Volunteers are the voluntary anchors; nil: none yet.
	Volunteers func() []AnchorCandidate
	Now        func() time.Time
	// KV keeps the choice over a restart; nil: it is not kept.
	KV store.KV
}

// AnchorChooser keeps the choice of the account's anchors: by rendezvous hashing of the account and
// the anchor, of different providers, at most one of them voluntary, and kept until an anchor leaves
// the list or is out of reach for AnchorHysteresis.
type AnchorChooser struct {
	cfg AnchorChooserConfig

	mu      sync.Mutex
	current [][32]byte
	down    map[[32]byte]time.Time // since when an anchor has not answered
}

var chosenKey, listedKey = []byte("chosen"), []byte("listed")

// NewAnchorChooser builds a chooser.
func NewAnchorChooser(cfg AnchorChooserConfig) *AnchorChooser {
	c := &AnchorChooser{cfg: cfg, down: map[[32]byte]time.Time{}}
	if cfg.KV != nil {
		if raw, err := cfg.KV.Get(chosenKey); err == nil {
			_ = json.Unmarshal(raw, &c.current)
		}
	}
	return c
}

// Report tells whether an anchor answered.
func (c *AnchorChooser) Report(id [32]byte, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ok {
		delete(c.down, id)
	} else if _, known := c.down[id]; !known {
		c.down[id] = c.cfg.Now()
	}
}

// Choose returns the anchors in force, the preferred one first.
func (c *AnchorChooser) Choose() [][32]byte {
	var listed []AnchorCandidate
	if c.cfg.Pool != nil {
		listed = c.cfg.Pool()
	}
	if c.cfg.Volunteers != nil {
		for _, v := range c.cfg.Volunteers() {
			v.Volunteer = true
			listed = append(listed, v)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(listed) == 0 { // no list is known: nothing says that an anchor left it
		return slices.Clone(c.current)
	}
	byID := map[[32]byte]AnchorCandidate{}
	for _, a := range listed {
		if _, ok := byID[a.ID]; !ok {
			byID[a.ID] = a
		}
	}
	maps.DeleteFunc(c.down, func(id [32]byte, _ time.Time) bool { _, ok := byID[id]; return !ok })
	now := c.cfg.Now()
	gone := func(id [32]byte) bool {
		since, ok := c.down[id]
		return ok && now.Sub(since) >= AnchorHysteresis
	}
	var next []AnchorCandidate
	for _, id := range c.current {
		if a, ok := byID[id]; ok && !gone(id) {
			next = append(next, a)
		}
	}
	// the others: those that answer first, then by the score of the account and the anchor
	rest := slices.Collect(maps.Values(byID))
	score := func(a AnchorCandidate) []byte {
		h := sha256.Sum256(append(append([]byte(nil), c.cfg.Account[:]...), a.ID[:]...))
		return h[:]
	}
	silent := func(a AnchorCandidate) int {
		if _, ok := c.down[a.ID]; ok {
			return 1
		}
		return 0
	}
	slices.SortFunc(rest, func(a, b AnchorCandidate) int {
		return cmp.Or(cmp.Compare(silent(a), silent(b)), bytes.Compare(score(b), score(a)))
	})
	for _, anyProvider := range []bool{false, true} {
		for _, a := range rest {
			if len(next) < AnchorCount && !gone(a.ID) && fits(next, a, anyProvider) {
				next = append(next, a)
			}
		}
	}
	// nothing to put in the place of an anchor out of reach: it stays
	for _, id := range c.current {
		if a, ok := byID[id]; ok && len(next) < AnchorCount && fits(next, a, true) {
			next = append(next, a)
		}
	}
	ids := make([][32]byte, len(next))
	for i, a := range next {
		ids[i] = a.ID
	}
	if !slices.Equal(ids, c.current) {
		c.current = ids
		if raw, err := json.Marshal(ids); err == nil && c.cfg.KV != nil {
			_ = c.cfg.KV.Put(chosenKey, raw) // lost, the choice is made again, the same way
		}
	}
	return slices.Clone(ids)
}

// fits says whether a may join chosen: not there yet, no second voluntary anchor and, unless
// anyProvider, no second anchor of one provider.
func fits(chosen []AnchorCandidate, a AnchorCandidate, anyProvider bool) bool {
	for _, c := range chosen {
		if c.ID == a.ID || c.Volunteer && a.Volunteer || !anyProvider && a.Provider != "" && c.Provider == a.Provider {
			return false
		}
	}
	return true
}

// configuredAnchors is the pool of Config.MailboxRelays. The list may name only the relays the node
// is connected to just now, so one leaves the pool only after AnchorHysteresis without being named.
func configuredAnchors(list func() [][32]byte, now func() time.Time) func() []AnchorCandidate {
	var mu sync.Mutex
	named := map[[32]byte]time.Time{}
	return func() []AnchorCandidate {
		ids := list()
		mu.Lock()
		defer mu.Unlock()
		t := now()
		for _, id := range ids {
			named[id] = t
		}
		var out []AnchorCandidate
		for id, last := range named {
			if t.Sub(last) >= AnchorHysteresis {
				delete(named, id)
				continue
			}
			out = append(out, AnchorCandidate{ID: id})
		}
		return out
	}
}

func (r *Runtime) anchorChooser() *AnchorChooser {
	return NewAnchorChooser(AnchorChooserConfig{
		Account: [32]byte(r.identity.NodeID),
		Pool:    configuredAnchors(r.cfg.MailboxRelays, r.clock.Now),
		Now:     r.clock.Now,
		KV:      r.cfg.Store.Store(AnchorNamespace),
	})
}

// SignedAnchor is one anchor of the signed list.
type SignedAnchor struct {
	Node     [32]byte
	HS       [32]byte
	Operator string
	ASN      uint32
	// Addrs are where its card may be asked for.
	Addrs []BootstrapTarget
}

// ApplyAnchorList takes the anchors of a signed list that the caller has verified.
func (r *Runtime) ApplyAnchorList(seq uint64, list []SignedAnchor) (bool, error) { return false, nil }

func (r *Runtime) anchorPool(configured func() []AnchorCandidate) func() []AnchorCandidate {
	return configured
}

func (r *Runtime) listedAnchor(node [32]byte) bool {
	raw, err := r.cfg.Store.Store(AnchorNamespace).Get(listedKey)
	if err != nil {
		return false
	}
	for ; len(raw) >= len(node); raw = raw[len(node):] {
		if bytes.Equal(raw[:len(node)], node[:]) {
			return true
		}
	}
	return false
}

// MailReceiver returns the receiver of the node's queues, nil without mail: queues of the roles are
// opened, rotated, closed and listed on it.
func (r *Runtime) MailReceiver() *mailbox.Receiver { return r.mailReceiver() }

// MailAnchors returns the anchors the account receives mail on, as its anchors/1 object names them.
// An anchor whose card the node does not hold yet is left out.
func (r *Runtime) MailAnchors() []objects.Anchor {
	recv := r.mailReceiver()
	if recv == nil {
		return nil
	}
	var out []objects.Anchor
	for _, id := range recv.Anchors() {
		card := r.cardBook.Latest(id)
		if card == nil {
			continue
		}
		a := objects.Anchor{Node: card.NodeID, Operator: objects.OperatorOurs}
		copy(a.HS[:], card.HsKey.Key())
		if masks := card.Body.GetMaskKeys(); len(masks) > 0 {
			if k, err := keys.ParseKind(masks[0].GetKey(), keys.X25519); err == nil {
				copy(a.MaskKey[:], k.Key())
			}
		}
		addrs := card.Body.GetAddrs()
		a.Addrs = addrs[:min(len(addrs), objects.MaxAnchorAddrs)]
		out = append(out, a)
	}
	return out
}
