package node

// The account card of this node (devices/2, prekeys/2, anchors/1, its queues) and the addresses of
// the accounts that introduced themselves to it: objects.md §6a and §10.1, services.md §4.2.1.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

const (
	// ownCardNamespace is the store namespace of the signed anchors of this account.
	ownCardNamespace = "v2/card"
	ownAnchorsKey    = "anchors"
	anchorsLife      = 30 * 24 * time.Hour
	// anchorsRenewBefore is how long the signed anchors must still last to be served again.
	anchorsRenewBefore = 15 * 24 * time.Hour
	// maxWantedAnchors bounds the anchors of others whose card is being asked for.
	maxWantedAnchors = 16
	// linkQueueWait bounds the wait for the queue of a new link; after a wait in vain links go
	// without one at once for linkQueuePause.
	linkQueueWait  = 8 * time.Second
	linkQueuePause = time.Minute
	// linkPowBits is the proof of work of a public link queue.
	linkPowBits = 20
)

var (
	// ErrNoCard is an account card that cannot be made yet: no anchor with a queue.
	ErrNoCard = errors.New("node: the account card is not ready: no anchor with a queue yet")
	// ErrAnchorUnknown is an anchor whose card the node does not hold yet; it is asked for, and a
	// later try finds it.
	ErrAnchorUnknown = errors.New("node: the anchor is not known yet")
)

// cardState is what the account card of a node needs between calls.
type cardState struct {
	linkMu sync.Mutex // one change of the cards of links at a time
	mu     sync.Mutex
	wanted map[[32]byte]bool // anchors of others being asked for
	// dhtAsked and dhtBusy: the anchors whose card the DHT was asked for, and when; those being asked now (anchorcard.go)
	dhtAsked map[[32]byte]time.Time
	dhtBusy  map[[32]byte]bool
	vain     time.Time            // when the queue of a link was last waited for in vain
	onLink   func([32]byte, bool) // told of letters by links
	fetched  map[[32]byte]string  // the link queue of a letter fetched, by its hash
	order    [][32]byte           // the hashes of fetched, the oldest first
}

// keptAnchors is the signed anchors of this account as the store keeps them.
type keptAnchors struct {
	Mark []byte `json:"mark"` // of what was signed
	Env  []byte `json:"env"`
}

// ownAnchors returns the anchors/1 object of list: the kept one while it says the same and lasts,
// otherwise a new one with a higher seq (the clock, never below the kept one plus one).
func (r *Runtime) ownAnchors(list []objects.Anchor) ([]byte, error) {
	h := sha256.New()
	for _, a := range list {
		h.Write(a.Node[:])
		h.Write(a.HS[:])
		h.Write(a.MaskKey[:])
		h.Write([]byte{byte(a.Operator), byte(len(a.Addrs))})
		for _, d := range a.Addrs {
			b, err := proto.MarshalOptions{Deterministic: true}.Marshal(d)
			if err != nil {
				return nil, err
			}
			h.Write(b)
		}
	}
	mark := h.Sum(nil)
	now := r.clock.Now()
	kv := r.cfg.Store.Store(ownCardNamespace)
	r.card.mu.Lock()
	defer r.card.mu.Unlock()
	var kept keptAnchors
	var seq uint64
	if raw, err := kv.Get([]byte(ownAnchorsKey)); err == nil && json.Unmarshal(raw, &kept) == nil {
		if e, err := objects.Parse(kept.Env); err == nil {
			seq = e.Seq
			if bytes.Equal(kept.Mark, mark) && time.Unix(int64(e.NotAfter), 0).Sub(now) >= anchorsRenewBefore {
				return kept.Env, nil
			}
		}
	}
	seq = max(uint64(now.Unix()), seq+1)
	var env []byte
	err := r.cfg.Account.WithSigner(func(s *keys.Signer) (err error) {
		env, err = objects.SealAnchors(s, seq, uint64(now.Add(anchorsLife).Unix()), list)
		return err
	})
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(keptAnchors{Mark: mark, Env: env})
	if err != nil {
		return nil, err
	}
	if err := kv.Put([]byte(ownAnchorsKey), raw); err != nil {
		return nil, err
	}
	return env, nil
}

// cardParts is the account card as others take it, with the anchors it names.
func (r *Runtime) cardParts() (devices, prekeys, anchors []byte, list []objects.Anchor, err error) {
	if list = r.MailAnchors(); len(list) == 0 {
		return nil, nil, nil, nil, ErrNoCard
	}
	if devices, err = r.currentDeviceList(r.clock.Now()); err != nil {
		return nil, nil, nil, nil, err
	}
	if prekeys = r.chatPrekeys(); prekeys == nil {
		return nil, nil, nil, nil, ErrNoCard
	}
	anchors, err = r.ownAnchors(list)
	return devices, prekeys, anchors, list, err
}

// queueRef names the first current queue of a slot that lies on an anchor of list. A queue has the
// same ID on both anchors; its reference names the anchor by its node ID.
func (r *Runtime) queueRef(role mailbox.QueueRole, name string, list []objects.Anchor) *chatpb.QueueRef {
	recv := r.mailReceiver()
	if recv == nil {
		return nil
	}
	for _, q := range recv.Current(role, name) {
		c := r.cardBook.Latest(q.Relay)
		if c == nil || !slices.ContainsFunc(list, func(a objects.Anchor) bool { return a.Node == c.NodeID }) {
			continue
		}
		return &chatpb.QueueRef{Anchor: c.NodeID[:], Queue: q.Queue[:], Role: chatpb.QueueRole(role), NotAfter: uint64(q.Expires.Unix())}
	}
	return nil
}

// AccountIntro is the introduction of this account (services.md §4.2.1).
func (r *Runtime) AccountIntro() (*chatpb.Intro, error) {
	devices, prekeys, anchors, list, err := r.cardParts()
	if err != nil {
		return nil, err
	}
	private, recovery := r.queueRef(mailbox.RolePrivate, "", list), r.queueRef(mailbox.RoleRecovery, "", list)
	if private == nil || recovery == nil {
		return nil, ErrNoCard
	}
	meet, err := r.MeetSecret()
	if err != nil {
		return nil, err
	}
	return &chatpb.Intro{Devices: devices, Prekeys: prekeys, Anchors: anchors, Private: private, Recovery: recovery, MeetSecret: meet}, nil
}

// chatIntro is AccountIntro for chat/2: nil while there is none.
func (r *Runtime) chatIntro() *chatpb.Intro {
	in, err := r.AccountIntro()
	if err != nil {
		return nil
	}
	return in
}

// chatCardHash names the version of the account card in every personal message; nil while there is
// no card.
func (r *Runtime) chatCardHash() []byte {
	devices, _, anchors, _, err := r.cardParts()
	if err != nil {
		return nil
	}
	return chatpb.CardHash(devices, anchors)
}

// LinkIntro is the parameter i of a link of this node (objects.md §10.1), over a queue of the
// link's own that ends at until; a public link asks proof of work of a deposit. The queue of a new
// link is waited for, a few seconds at most; ErrNoCard: there is none to give.
func (r *Runtime) LinkIntro(name string, until time.Time, public bool) ([]byte, error) {
	recv := r.mailReceiver()
	if recv == nil {
		return nil, ErrNoCard
	}
	slot := mailbox.Slot{Role: mailbox.RoleLink, Name: name, Until: until, Public: public}
	if public {
		slot.PowBits = linkPowBits
	}
	if len(recv.Current(mailbox.RoleLink, name)) == 0 {
		if err := recv.Open(slot); err != nil {
			return nil, err
		}
	}
	devices, prekeys, anchors, list, err := r.cardParts()
	if err != nil {
		return nil, err
	}
	q := r.awaitQueue(mailbox.RoleLink, name, list)
	if q == nil {
		return nil, ErrNoCard
	}
	return proto.Marshal(&chatpb.LinkIntro{Devices: devices, Prekeys: prekeys, Anchors: anchors, Queue: q})
}

// awaitQueue is queueRef of a slot just opened: the receiver makes the queue in its next round, which
// the opening asked for.
func (r *Runtime) awaitQueue(role mailbox.QueueRole, name string, list []objects.Anchor) *chatpb.QueueRef {
	r.card.mu.Lock()
	vain := r.card.vain
	r.card.mu.Unlock()
	deadline := time.Now().Add(linkQueueWait)
	for {
		q := r.queueRef(role, name, list)
		if q != nil || time.Since(vain) < linkQueuePause || r.Background() == BackgroundSuspended {
			return q
		}
		if time.Now().After(deadline) {
			r.card.mu.Lock()
			r.card.vain = time.Now()
			r.card.mu.Unlock()
			return nil
		}
		select {
		case <-r.ctx.Done():
			return nil
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// CloseLinkQueue ends the queue of a link that was revoked or used.
func (r *Runtime) CloseLinkQueue(name string) error {
	recv := r.mailReceiver()
	if recv == nil {
		return nil
	}
	return recv.CloseSlot(mailbox.RoleLink, name)
}

// OpenSpaceQueue asks for the queue of this account in a space; the next round of the receiver
// makes it.
func (r *Runtime) OpenSpaceQueue(space string) error {
	recv := r.mailReceiver()
	if recv == nil {
		return ErrNoCard
	}
	return recv.Open(mailbox.Slot{Role: mailbox.RoleSpace, Name: space})
}

// introAddresses is where letters reach an account: what it introduced itself with, and a newer
// private queue it announced since.
type introAddresses struct {
	r         *Runtime
	known     *chat.KnownDir
	announced chat.MailDirectory // nil: none
}

// Addresses implements chat.Addresses.
func (a introAddresses) Addresses(peer [32]byte) chat.PeerAddresses {
	var out chat.PeerAddresses
	got, ok := a.known.Introduced(peer)
	if ok {
		out.Private = a.r.targets(got.Private, got.Anchors)
		out.Recovery = a.r.targets(got.Recovery, got.Anchors)
	}
	if a.announced == nil {
		return out
	}
	if t, said := a.announced.Get(peer); said {
		newer := !ok || got.Private == nil || t.Queue != [16]byte(got.Private.GetQueue()) && t.NotAfter.Unix() > int64(got.Private.GetNotAfter())
		if newer {
			out.Private = []chat.MailTarget{t}
		}
	}
	return out
}

// AddressesOf implements chat.DeviceAddresses: what a device of the account introduced itself with,
// and a newer private queue it announced since.
func (a introAddresses) AddressesOf(peer, device [32]byte) (chat.PeerAddresses, bool) {
	var out chat.PeerAddresses
	var got chat.Introduction
	var ok bool
	if a.known != nil {
		if got, ok = a.known.IntroducedBy(peer, device); ok {
			out.Private = a.r.targets(got.Private, got.Anchors)
		}
	}
	if a.announced != nil {
		if t, said := a.announced.Get(chat.MailDeviceKey(peer, device)); said &&
			(!ok || t.Queue != [16]byte(got.Private.GetQueue()) && t.NotAfter.Unix() > int64(got.Private.GetNotAfter())) {
			out.Private = []chat.MailTarget{t}
		}
	}
	return out, len(out.Private) > 0
}

// targets is a queue on each anchor of its account, the anchor the reference names first. An anchor
// whose card the node lacks is asked for and named by its node ID: a deposit into it fails with
// ErrAnchorUnknown and is tried again.
func (r *Runtime) targets(q *chatpb.QueueRef, list []objects.Anchor) []chat.MailTarget {
	if q == nil {
		return nil // the intro of a link has no recovery queue
	}
	var out []chat.MailTarget
	cs := r.cardBook.LatestCards(0)
	// an admission queue is written to on the anchor of its pointer only (depositUnnamed), whose card is
	// taken from the signed list: nothing its introduction names is dialed
	admit := r.admitQueue(q.GetQueue())
	for _, a := range list {
		if admit && !bytes.Equal(a.Node[:], q.GetAnchor()) {
			continue
		}
		t := chat.MailTarget{Relay: a.Node, NotAfter: time.Unix(int64(q.GetNotAfter()), 0)}
		copy(t.Queue[:], q.GetQueue())
		if c := cardOfListed(cs, SignedAnchor{Node: a.Node, HS: a.HS}); c != nil {
			t.Relay, t.RelayCard = c.DeviceID, c.Env.Raw
		} else if !admit {
			r.wantAnchor(a)
		}
		if bytes.Equal(a.Node[:], q.GetAnchor()) {
			out = slices.Insert(out, 0, t)
		} else {
			out = append(out, t)
		}
	}
	return out
}

// wantAnchor asks an anchor of somebody else for its card at the addresses its account signed, and
// takes only the card of that node and handshake key. One request per anchor at a time.
func (r *Runtime) wantAnchor(a objects.Anchor) {
	r.card.mu.Lock()
	if r.card.wanted == nil {
		r.card.wanted = map[[32]byte]bool{}
	}
	busy := r.card.wanted[a.Node] || len(r.card.wanted) >= maxWantedAnchors
	if !busy {
		r.card.wanted[a.Node] = true
	}
	r.card.mu.Unlock()
	if busy || r.ctx.Err() != nil || r.Background() == BackgroundSuspended {
		if !busy {
			r.doneWanting(a.Node)
		}
		return
	}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer r.doneWanting(a.Node)
		if r.fetchAnchorCard(r.ctx, a) {
			r.RetryChat(nil)
		}
	}()
}

func (r *Runtime) doneWanting(node [32]byte) {
	r.card.mu.Lock()
	delete(r.card.wanted, node)
	r.card.mu.Unlock()
}

func (r *Runtime) fetchAnchorCard(ctx context.Context, a objects.Anchor) bool {
	card, hs, targets := r.anchorWays(ctx, a)
	if card != nil {
		return r.IngestPeerCard(card.Env.Raw) == nil
	}
	if r.namedAddressBarred() {
		// the card from the DHT needs no dial of an address somebody named
		r.wantAnchorDHT(a.Node, hs[:])
		return false
	}
	for _, t := range targets {
		var opt DialOpt
		if r.anchorDialHook != nil {
			opt = r.anchorDialHook(t)
		}
		dctx, cancel := context.WithTimeout(ctx, anchorCardTimeout)
		res, err := r.DialBootstrap(dctx, t, opt)
		cancel()
		if err != nil || res.Card == nil || cardOfListed([]*objects.Card{res.Card}, SignedAnchor{Node: a.Node, HS: hs}) == nil {
			continue
		}
		if r.IngestPeerCard(res.Card.Env.Raw) == nil {
			return true
		}
	}
	return false
}

// unknownAnchor is the error of a mailbox relay without a card.
func unknownAnchor(relay [32]byte) error { return fmt.Errorf("%w (%x)", ErrAnchorUnknown, relay[:4]) }

// OfferLink takes the intro of a link this node opens (links.Intros).
func (r *Runtime) OfferLink(account [32]byte, in *chatpb.LinkIntro) error {
	kd, ok := r.chatDirectory().(interface {
		OfferLink([32]byte, *chatpb.LinkIntro) error
	})
	if !ok {
		return ErrNoCard
	}
	if err := kd.OfferLink(account, in); err != nil {
		return err
	}
	r.RetryChat((*NodeID)(&account)) // what waits for it may go by the queue of the link
	return nil
}

// SpaceMail is how letters reach this node in a space, for its records in the log of the space: the
// anchors (at most two), its queue there, and the keys letters to it as a member are sealed to. A
// part that is not there yet is nil; the queue is asked for and made by the next round of the receiver.
func (r *Runtime) SpaceMail(space string) (anchors []objects.Anchor, queue *chatpb.QueueRef, sealKey, kem []byte) {
	recv := r.mailReceiver()
	if recv == nil {
		return nil, nil, nil, nil
	}
	if keeper, ok := any(r.Chat()).(interface {
		MemberPublic() ([]byte, []byte, error)
	}); ok {
		if s, k, err := keeper.MemberPublic(); err == nil {
			sealKey, kem = s, k
		}
	}
	if len(recv.Current(mailbox.RoleSpace, space)) == 0 {
		if err := r.OpenSpaceQueue(space); err != nil {
			r.log.Debug("node: space queue", "err", err)
		}
	}
	list := r.MailAnchors()
	list = list[:min(len(list), 2)]
	return list, r.queueRef(mailbox.RoleSpace, space, list), sealKey, kem
}

// CloseSpaceQueue ends the queue of a space this node left.
func (r *Runtime) CloseSpaceQueue(space string) error {
	recv := r.mailReceiver()
	if recv == nil {
		return nil
	}
	return recv.CloseSlot(mailbox.RoleSpace, space)
}

// OnLinkLetter sets who is told that an account introduced itself in the queue of a link; public:
// the standing link of the node, otherwise a personal one.
func (r *Runtime) OnLinkLetter(fn func(account [32]byte, public bool)) {
	r.card.mu.Lock()
	r.card.onLink = fn
	r.card.mu.Unlock()
}

// PersonalLinkPrefix starts the name of the queue of a personal link; the pass of its invitation, in
// hex, follows.
const PersonalLinkPrefix = "pass:"

// linkTaken ends a personal link with the first introduction that came into its queue.
func (r *Runtime) linkTaken(svc *chat.Service) func(mailbox.QueueRole, string, []byte) {
	return func(role mailbox.QueueRole, name string, blob []byte) {
		if role == mailbox.RoleLink && strings.HasPrefix(name, PersonalLinkPrefix) && svc.TookIntro(blob) {
			r.endPersonalLink(name)
		}
	}
}

// maxFetched bounds the letters of link queues remembered until they are opened.
const maxFetched = 256

// linkFetched remembers the queue of a letter fetched from the queue of a link.
func (r *Runtime) linkFetched(role mailbox.QueueRole, name string, blob []byte) {
	if role != mailbox.RoleLink {
		return
	}
	r.card.mu.Lock()
	defer r.card.mu.Unlock()
	if r.card.fetched == nil {
		r.card.fetched = map[[32]byte]string{}
	}
	h := sha256.Sum256(blob)
	if _, ok := r.card.fetched[h]; !ok {
		// the order holds the hashes already told of too, until it is gone through
		for len(r.card.fetched) >= maxFetched {
			delete(r.card.fetched, r.card.order[0])
			r.card.order = r.card.order[1:]
		}
		if len(r.card.order) >= 2*maxFetched {
			r.card.order = slices.DeleteFunc(r.card.order, func(o [32]byte) bool { _, ok := r.card.fetched[o]; return !ok })
		}
		r.card.order = append(r.card.order, h)
	}
	r.card.fetched[h] = name
}

// linkIntroduced tells of an introduction that held in a letter of a link queue. A personal link is
// told of once: the other letters fetched from its queue are those of a stranger.
func (r *Runtime) linkIntroduced(account [32]byte, envelope []byte) {
	h := sha256.Sum256(envelope)
	r.card.mu.Lock()
	name, ok := r.card.fetched[h]
	delete(r.card.fetched, h)
	public := !strings.HasPrefix(name, PersonalLinkPrefix)
	if ok && !public {
		maps.DeleteFunc(r.card.fetched, func(_ [32]byte, n string) bool { return n == name })
	}
	r.card.mu.Unlock()
	if ok && !strings.HasPrefix(name, admitPrefix) { // a join request is no word by a contact link
		r.TellLinkLetter(account, public)
	}
}

// TellLinkLetter tells who listens (OnLinkLetter) of a letter by a link.
func (r *Runtime) TellLinkLetter(account [32]byte, public bool) {
	r.card.mu.Lock()
	told := r.card.onLink
	r.card.mu.Unlock()
	if told != nil {
		told(account, public)
	}
}

// endPersonalLink closes the queue of a personal link and revokes its pass.
func (r *Runtime) endPersonalLink(name string) {
	if err := r.CloseLinkQueue(name); err != nil {
		r.log.Warn("node: the queue of a used link", "err", err)
	}
	var id access.PassID
	b, err := hex.DecodeString(strings.TrimPrefix(name, PersonalLinkPrefix))
	if err != nil || len(b) != len(id) || r.accessMgr == nil {
		return
	}
	copy(id[:], b)
	if _, err := r.RevokeAccess(r.ctx, id); err != nil && !errors.Is(err, access.ErrNotFound) {
		r.log.Warn("node: the pass of a used link", "err", err)
	}
}

// AnchorCard is the card of the anchor of node ID node that a record of a member may carry: the
// public card of a server that keeps mail, within the bound of a record; nil when the node holds none.
func (r *Runtime) AnchorCard(node [32]byte) []byte {
	for _, c := range r.cardBook.LatestCards(0) {
		if c.NodeID == node && anchorCard(c) && len(c.Env.Raw) <= convlog.MaxAnchorCard {
			return bytes.Clone(c.Env.Raw)
		}
	}
	return nil
}
