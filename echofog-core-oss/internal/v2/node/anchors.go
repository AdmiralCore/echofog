package node

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/chat"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/relay"
	"github.com/echofog/echofog-core/internal/v2/session"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// AnchorHysteresis is how long a chosen anchor must be out of reach before another takes its place.
const AnchorHysteresis = 30 * time.Minute

// AnchorCount is how many anchors an account receives mail on.
const AnchorCount = objects.MaxAnchors

// AnchorNamespace is the store namespace of the chosen anchors.
const AnchorNamespace = "v2/mailbox/anchors"

const (
	// ownAnchorPause is the longest pause of a carrier pair of an anchor the node receives mail on:
	// shorter than the receiver's own pause between tries, so no try of it meets a closed pair. Other
	// nodes keep the ordinary backoff (H15).
	ownAnchorPause = 15 * time.Second
	// ownAnchorHold is how long a pair stays so after the last try of the receiver: an anchor that is
	// the node's no more is not tried, and its pairs fall back to the ordinary backoff.
	ownAnchorHold = 2 * time.Minute
	// ownAnchorDialTerm ends a dial of an anchor of the node: the loop that fetches the mail has no term of its own, and every
	// other dial of the anchor waits for the one that runs.
	ownAnchorDialTerm = 30 * time.Second
)

func (r *Runtime) holdAnchorPairs(attempts []carrier.Attempt) {
	for _, a := range attempts {
		if a.Kind == carrier.AttemptCarrier && a.Addr != nil {
			r.policy.HoldShort(pairOfAttempt(a), ownAnchorPause, ownAnchorHold)
		}
	}
}

// ownAnchorDialer reaches the anchors this node receives mail on.
func (r *Runtime) ownAnchorDialer() mailbox.Dialer {
	return anchorDialer{r: r, dial: mailboxDialer{r: r, opts: func(device [32]byte) DialOpt {
		opt := r.clientDialOpt(device)
		opt.ownAnchor = true
		return opt
	}}}
}

// anchorDialer writes in the journal how the node gets back to an anchor.
type anchorDialer struct {
	r    *Runtime
	dial mailbox.Dialer
}

func (d anchorDialer) Dial(ctx context.Context, device [32]byte) (mailbox.Conn, error) {
	term := cmp.Or(d.r.anchorDialTerm, ownAnchorDialTerm)
	dctx, cancel := context.WithTimeout(ctx, term)
	defer cancel()
	conn, err := d.dial.Dial(dctx, device)
	if !errors.Is(ctx.Err(), context.Canceled) {
		d.r.noteAnchorDial(device, err)
	}
	return conn, err
}

// noteAnchorDial writes one line when an anchor is lost, with what that try met, and one when it
// answers again, with what the last failed try met: tries made at once meet different things in turn,
// and a change of reason is not written. The line names no address and only the start of the device.
func (r *Runtime) noteAnchorDial(device [32]byte, err error) {
	if err == nil {
		if reason, lost := r.anchorLost.LoadAndDelete(device); lost {
			r.log.Info("anchor: reconnect", "anchor", chat.ShortID(device[:]), "reason", reason, "ok", true)
		}
		return
	}
	var backoff *session.PathBackoffError
	reason := "failed"
	switch {
	case errors.As(err, &backoff):
		reason = "paused"
	case errors.Is(err, ErrNoPeerCard):
		reason = "no-card"
	case errors.Is(err, errCarrierDial):
		reason = "unreachable"
	case errors.Is(err, context.DeadlineExceeded):
		reason = "timeout"
	}
	if _, lost := r.anchorLost.Swap(device, reason); !lost {
		r.log.Info("anchor: reconnect", "anchor", chat.ShortID(device[:]), "reason", reason, "ok", false)
	}
}

// AnchorCandidate is an anchor the account may choose.
type AnchorCandidate struct {
	ID        [32]byte
	Volunteer bool
	// SecondOnly: taken only as the second of the two while ours are there (a volunteer whose
	// record this node found itself).
	SecondOnly bool
	// Provider names who hosts it (an autonomous system or an operator); empty: not known.
	Provider string
	// Owner names who runs it and Net24 the /24 of its address; empty: not known.
	Owner, Net24 string
	// Nets is the /16 (IPv4) or /32 (IPv6) a session to it went to (AnchorChooserConfig.Seen); empty: not known.
	Nets string
}

// AnchorChooserConfig configures an AnchorChooser.
type AnchorChooserConfig struct {
	Account [32]byte
	// Pool are the anchors of the signed list and those of the build.
	Pool func() []AnchorCandidate
	// Volunteers are the voluntary anchors; nil: none yet.
	Volunteers func() []AnchorCandidate
	Now        func() time.Time
	// KV keeps the choice and the networks seen of the candidates over a restart; nil: neither is kept.
	KV store.KV
	// Seen is the network a session to the anchor went to, "" when none was seen; nil: nothing is known.
	Seen func(id [32]byte) string
	// Diversity is told when the choice stops being, or becomes again, one of different networks; nil: nobody.
	Diversity func(diverse bool)
}

// AnchorChooser keeps the choice of the account's anchors: by rendezvous hashing of the account and
// the anchor, of different providers and networks while there are such, at most one of them voluntary (two while ours are gone), and kept until an anchor leaves
// the list or is out of reach for AnchorHysteresis.
type AnchorChooser struct {
	cfg AnchorChooserConfig

	mu      sync.Mutex
	current [][32]byte
	down    map[[32]byte]time.Time // since when an anchor has not answered
	// unnamed are the anchors kept over a restart that no list has named since: they count as named
	// for AnchorHysteresis after started, while the relays are still being found.
	unnamed map[[32]byte]bool
	started time.Time
	// volunteers are the voluntary anchors of the last choice. Ours are out of reach since
	// oursSilent (one failed and none answered since), and none of ours is known since noOurs.
	volunteers         map[[32]byte]bool
	oursSilent, noOurs time.Time
	// shared: two of the last choice are of one network or provider.
	shared bool
	// nets are the networks seen of the candidates, also in earlier runs.
	nets map[[32]byte]string
}

// keptNet is one network as it is stored.
type keptNet struct {
	ID  [32]byte
	Net string
}

var chosenKey, listKey, netsKey = []byte("chosen"), []byte("list"), []byte("nets")

// NewAnchorChooser builds a chooser.
func NewAnchorChooser(cfg AnchorChooserConfig) *AnchorChooser {
	c := &AnchorChooser{cfg: cfg, down: map[[32]byte]time.Time{}, nets: map[[32]byte]string{}}
	if cfg.KV != nil {
		if raw, err := cfg.KV.Get(chosenKey); err == nil {
			_ = json.Unmarshal(raw, &c.current)
		}
		var kept []keptNet
		if raw, err := cfg.KV.Get(netsKey); err == nil && json.Unmarshal(raw, &kept) == nil {
			for _, n := range kept {
				c.nets[n.ID] = n.Net
			}
		}
	}
	if len(c.current) > 0 {
		c.started, c.unnamed = cfg.Now(), map[[32]byte]bool{}
		for _, id := range c.current {
			c.unnamed[id] = true
		}
	}
	return c
}

// Report tells whether an anchor answered.
func (c *AnchorChooser) Report(id [32]byte, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.volunteers[id] {
		if ok {
			c.oursSilent = time.Time{}
		} else if c.oursSilent.IsZero() {
			c.oursSilent = c.cfg.Now()
		}
	}
	if ok {
		delete(c.down, id)
	} else if _, known := c.down[id]; !known {
		c.down[id] = c.cfg.Now()
	}
}

// Choose returns the anchors in force, the preferred one first.
func (c *AnchorChooser) Choose() [][32]byte {
	was := c.Diverse()
	ids := c.choose()
	if now := c.Diverse(); now != was && c.cfg.Diversity != nil {
		c.cfg.Diversity(now)
	}
	return ids
}

func (c *AnchorChooser) choose() [][32]byte {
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
	if c.cfg.Seen != nil {
		c.takeNets(byID)
	}
	now := c.cfg.Now()
	if now.Sub(c.started) >= AnchorHysteresis {
		c.unnamed = nil
	}
	for _, id := range c.current {
		if _, ok := byID[id]; ok {
			delete(c.unnamed, id)
		} else if c.unnamed[id] {
			byID[id] = AnchorCandidate{ID: id, Nets: c.nets[id]}
		}
	}
	maps.DeleteFunc(c.down, func(id [32]byte, _ time.Time) bool { _, ok := byID[id]; return !ok })
	gone := func(id [32]byte) bool {
		since, ok := c.down[id]
		return ok && now.Sub(since) >= AnchorHysteresis
	}
	c.volunteers = map[[32]byte]bool{}
	known := false
	for id, a := range byID {
		if a.Volunteer {
			c.volunteers[id] = true
		} else {
			known = true
		}
	}
	if known {
		c.noOurs = time.Time{}
	} else if c.noOurs.IsZero() {
		c.noOurs = now
	}
	long := func(since time.Time) bool { return !since.IsZero() && now.Sub(since) >= AnchorHysteresis }
	alone := long(c.oursSilent) || long(c.noOurs) // two volunteers may be chosen
	// the kept ones stay while they are in the list and within reach, and follow the rules of a
	// choice: two volunteers only while ours are gone, and one provider only while there is no other
	var next []AnchorCandidate
	another := func() bool {
		for id, a := range byID {
			if _, silent := c.down[id]; !silent && !slices.Contains(c.current, id) && fits(next, a, false, alone) {
				return true
			}
		}
		return false
	}
	kept := slices.Clone(c.current) // those that may only join another go last
	slices.SortStableFunc(kept, func(a, b [32]byte) int {
		rank := func(id [32]byte) int {
			if byID[id].SecondOnly {
				return 1
			}
			return 0
		}
		return cmp.Compare(rank(a), rank(b))
	})
	for _, id := range kept {
		if a, ok := byID[id]; ok && !gone(id) && fits(next, a, true, alone) && (fits(next, a, false, alone) || !another()) {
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
	// a second volunteer only when nothing else fills the place
	for _, two := range []bool{false, alone} {
		for _, anyProvider := range []bool{false, true} {
			for _, a := range rest {
				if len(next) < AnchorCount && !gone(a.ID) && fits(next, a, anyProvider, two) {
					next = append(next, a)
				}
			}
		}
	}
	// nothing to put in the place of an anchor out of reach: it stays
	for _, id := range kept {
		if a, ok := byID[id]; ok && len(next) < AnchorCount && fits(next, a, true, alone) {
			next = append(next, a)
		}
	}
	c.shared = false
	for i, a := range next {
		c.shared = c.shared || slices.ContainsFunc(next[i+1:], func(b AnchorCandidate) bool { return together(a, b) })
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

// takeNets gives every candidate the network seen of it, in this run or an earlier one, and keeps what is new. Only
// candidates are kept, not everyone the node has dialed.
func (c *AnchorChooser) takeNets(byID map[[32]byte]AnchorCandidate) {
	dirty := false
	for id, a := range byID {
		if a.Nets = c.cfg.Seen(id); a.Nets == "" {
			a.Nets = c.nets[id]
		} else if c.nets[id] != a.Nets {
			c.nets[id], dirty = a.Nets, true
		}
		byID[id] = a
	}
	if !dirty || c.cfg.KV == nil {
		return
	}
	// over the bound those that are candidates no more go
	maps.DeleteFunc(c.nets, func(id [32]byte, _ string) bool { _, ok := byID[id]; return !ok && len(c.nets) > maxSeenNets })
	kept := make([]keptNet, 0, len(c.nets))
	for id, n := range c.nets {
		kept = append(kept, keptNet{ID: id, Net: n})
	}
	if raw, err := json.Marshal(kept); err == nil {
		_ = c.cfg.KV.Put(netsKey, raw) // lost, they are seen again
	}
}

// Diverse reports whether no two anchors of the last choice share a network or a provider.
func (c *AnchorChooser) Diverse() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.shared
}

// maxSeenNets bounds the networks remembered, as many as the cards the book holds.
const maxSeenNets = 4096

// noteSeenNet remembers the network a direct session this node dialed went to. It is what anchors are compared by: the
// addresses of a card are the operator's word, and only say where to dial. It stays when the session ends, so that an
// anchor left for being in the network of another is not taken for a different one again.
func (r *Runtime) noteSeenNet(est *session.Established) {
	ip := est.Remote.Addr().Unmap()
	if est.Kind != mux.PathDirect || !ip.IsValid() || !relay.PublicAddr(ip) {
		return
	}
	bits := 16
	if ip.Is6() {
		bits = 32
	}
	r.seenMu.Lock()
	defer r.seenMu.Unlock()
	if r.seenNets == nil {
		r.seenNets = map[[32]byte]string{}
	}
	if _, known := r.seenNets[est.Peer.DeviceID]; known || len(r.seenNets) < maxSeenNets {
		r.seenNets[est.Peer.DeviceID] = netip.PrefixFrom(ip, bits).Masked().String()
	}
}

func (r *Runtime) seenNet(device [32]byte) string {
	r.seenMu.Lock()
	defer r.seenMu.Unlock()
	return r.seenNets[device]
}

// together says whether two anchors are of one provider or of one network, so that one outage or one operator may
// take both. The provider of a volunteer is its network.
func together(x, y AnchorCandidate) bool {
	if x.Provider != "" && x.Provider == y.Provider {
		return true
	}
	nets := func(a AnchorCandidate) []string {
		return slices.DeleteFunc(strings.Fields(a.Nets+" "+a.Provider), func(n string) bool { return !strings.Contains(n, "/") })
	}
	of := nets(y)
	return slices.ContainsFunc(nets(x), func(n string) bool { return slices.Contains(of, n) })
}

// fits says whether a may join chosen: not there yet and, unless anyProvider, no second anchor of
// one provider or network. An anchor that is SecondOnly is the first only while ours are gone
// (twoVolunteers). With a voluntary one among the two they share no owner, provider or /24, and both
// are voluntary only with twoVolunteers.
func fits(chosen []AnchorCandidate, a AnchorCandidate, anyProvider, twoVolunteers bool) bool {
	same := func(x, y string) bool { return x != "" && x == y }
	if a.SecondOnly && len(chosen) == 0 && !twoVolunteers {
		return false
	}
	for _, c := range chosen {
		if c.ID == a.ID || !anyProvider && together(c, a) {
			return false
		}
		if !c.Volunteer && !a.Volunteer {
			continue
		}
		if c.Volunteer && a.Volunteer && !twoVolunteers ||
			same(c.Owner, a.Owner) || same(c.Provider, a.Provider) || same(c.Net24, a.Net24) {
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
	cfg := AnchorChooserConfig{
		Account: [32]byte(r.identity.NodeID),
		Pool:    r.anchorPool(configuredAnchors(r.cfg.MailboxRelays, r.clock.Now)),
		Now:     r.clock.Now,
		KV:      r.cfg.Store.Store(AnchorNamespace),
		Seen:    r.seenNet,
		Diversity: func(diverse bool) {
			r.anchorsShared.Store(!diverse)
			if !diverse {
				r.log.Info("anchors-not-diverse")
			}
		},
	}
	if r.cfg.NoVolunteerAnchors {
		return NewAnchorChooser(cfg)
	}
	var chooser *AnchorChooser
	ours := cfg.Pool
	book := NewVolunteerBook(VolunteerBookConfig{
		Now:   r.clock.Now,
		KV:    r.cfg.Store.Store(AnchorNamespace),
		Found: r.volunteersFound,
		Ours: func() (out [][32]byte) {
			for _, a := range ours() {
				out = append(out, a.ID)
			}
			return out
		},
		Alive:  r.anchorAlive,
		Report: func(id [32]byte, ok bool) { chooser.Report(id, ok) },
	})
	cfg.Volunteers = book.Pool
	chooser = NewAnchorChooser(cfg)
	r.volunteerBook = book
	r.wg.Add(1)
	go r.watchVolunteers(book)
	return chooser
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

// signedList is the signed list in force, as it is kept in the store.
type signedList struct {
	Seq     uint64
	Anchors []SignedAnchor
}

// anchorBook holds the signed list of a node.
type anchorBook struct {
	mu     sync.Mutex
	loaded bool
	list   signedList
	// staleAt is when an older list was last said in the journal.
	staleAt time.Time
}

const (
	// anchorCardEvery is how often the cards of listed anchors that the node lacks are asked for.
	anchorCardEvery   = time.Minute
	anchorCardTimeout = 30 * time.Second
	anchorCardDials   = 4
	// anchorStaleEvery is the least time between two journal lines about an older list.
	anchorStaleEvery = time.Minute
)

func (r *Runtime) signedList() signedList {
	b := &r.anchorBook
	b.mu.Lock()
	defer b.mu.Unlock()
	r.loadListLocked()
	return b.list
}

func (r *Runtime) loadListLocked() {
	b := &r.anchorBook
	if b.loaded {
		return
	}
	raw, err := r.cfg.Store.Store(AnchorNamespace).Get(listKey)
	switch {
	case errors.Is(err, store.ErrNotFound):
		b.loaded = true
	case err == nil:
		b.loaded = true
		if json.Unmarshal(raw, &b.list) != nil {
			b.list = signedList{}
		}
	}
}

// ApplyAnchorList takes the anchors of a signed list that the caller has verified: from the build, the
// settings or elsewhere. Only a seq above the one in force replaces it; the answer says whether it
// did. The listed anchors are what the node chooses its own from, and as forwarding relays they have a
// larger quota on its mailbox.
func (r *Runtime) ApplyAnchorList(seq uint64, list []SignedAnchor) (bool, error) {
	b := &r.anchorBook
	b.mu.Lock()
	defer b.mu.Unlock()
	r.loadListLocked()
	if !b.loaded {
		return false, errors.New("node: the anchor list in force cannot be read")
	}
	if seq <= b.list.Seq {
		// An older list is said once a minute, with the seq of both lists and nothing else of them; the
		// same seq is an ordinary start with the list that was applied before.
		if now := r.clock.Now(); seq < b.list.Seq && now.Sub(b.staleAt) >= anchorStaleEvery {
			b.staleAt = now
			r.log.Info("anchor: list older than the one in force", "seq", seq, "held", b.list.Seq)
		}
		return false, nil
	}
	next := signedList{Seq: seq, Anchors: slices.Clone(list)}
	raw, err := json.Marshal(next)
	if err != nil {
		return false, fmt.Errorf("node: anchor list: %w", err)
	}
	if err := r.cfg.Store.Store(AnchorNamespace).Put(listKey, raw); err != nil {
		return false, fmt.Errorf("node: anchor list: %w", err)
	}
	b.list = next
	select {
	case r.anchorKick <- struct{}{}:
	default:
	}
	return true, nil
}

func (r *Runtime) listedAnchor(node [32]byte) bool {
	return slices.ContainsFunc(r.signedList().Anchors, func(a SignedAnchor) bool { return a.Node == node })
}

// cardOfListed returns the card among cs that is the one the list names: of its node and handshake key.
func cardOfListed(cs []*objects.Card, a SignedAnchor) *objects.Card {
	for _, c := range cs {
		if c.NodeID == a.Node && bytes.Equal(c.HsKey.Key(), a.HS[:]) {
			return c
		}
	}
	return nil
}

// anchorPool is the pool of the choice: the listed anchors whose card the node holds, and while they
// are fewer than an account needs, the configured relays too.
func (r *Runtime) anchorPool(configured func() []AnchorCandidate) func() []AnchorCandidate {
	return func() []AnchorCandidate {
		own := configured()
		var out []AnchorCandidate
		cs := r.cardBook.LatestCards(0)
		for _, a := range r.signedList().Anchors {
			if c := cardOfListed(cs, a); c != nil {
				out = append(out, AnchorCandidate{ID: c.DeviceID, Provider: fmt.Sprintf("as%d", a.ASN)})
			}
		}
		if len(out) >= AnchorCount {
			return out
		}
		for _, o := range own {
			if _, volunteer := r.volunteerOf(o.ID); volunteer {
				continue // chosen from by the rules of volunteers only
			}
			if !slices.ContainsFunc(out, func(a AnchorCandidate) bool { return a.ID == o.ID }) {
				out = append(out, o)
			}
		}
		return out
	}
}

// fetchAnchorCards asks the listed anchors whose card the node lacks for it, at the addresses of the
// list, and takes only the card the list names. It says whether any came.
func (r *Runtime) fetchAnchorCards(ctx context.Context) bool {
	var (
		wg   sync.WaitGroup
		came atomic.Bool
	)
	slots := make(chan struct{}, anchorCardDials)
	cs := r.cardBook.LatestCards(0)
	for _, a := range r.signedList().Anchors {
		if cardOfListed(cs, a) != nil || ctx.Err() != nil {
			continue
		}
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			for _, t := range a.Addrs {
				var opt DialOpt
				if r.anchorDialHook != nil {
					opt = r.anchorDialHook(t)
				}
				dctx, cancel := context.WithTimeout(ctx, anchorCardTimeout)
				res, err := r.DialBootstrap(dctx, t, opt)
				cancel()
				if err != nil || res.Card == nil || cardOfListed([]*objects.Card{res.Card}, a) == nil {
					continue
				}
				if r.IngestPeerCard(res.Card.Env.Raw) == nil {
					came.Store(true)
					return
				}
			}
		}()
	}
	wg.Wait()
	return came.Load()
}

// keepAnchorCards fetches the cards of the listed anchors until the node ends, and tells recv of the
// new ones.
func (r *Runtime) keepAnchorCards(recv *mailbox.Receiver) {
	for {
		if r.Background() != BackgroundSuspended && r.fetchAnchorCards(r.ctx) {
			recv.Wake()
		}
		select {
		case <-r.ctx.Done():
			return
		case <-r.anchorKick:
		case <-time.After(anchorCardEvery):
		}
	}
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
		if len(r.signedList().Anchors) > 0 && !r.listedAnchor(card.NodeID) {
			a.Operator = objects.OperatorVolunteer // not one of the signed list
		}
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
