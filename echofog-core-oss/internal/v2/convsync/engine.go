// Package convsync carries the conversation log of v1 (internal/services/convlog) over chat/2: the
// signed events and the version-vector sync travel as the content of end-to-end messages
// (PersonalMessageProto.conv_event and conv_sync, services.md 4.4), to the accounts of a direct chat or
// of a group, whatever device they use. The log decides everything about a conversation (order,
// membership, rights at the point of an event); this package only moves its bytes.
//
// Accounts are named by their Ed25519 public key (the log's author) and addressed by the node ID of
// that key (SHA-256 of its akey); the chat service picks the device.
package convsync

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"math/big"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/ratelimit"
	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/store"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// Limits of the transport.
const (
	// MeshLimit is the group size up to which an author sends an event to every member.
	MeshLimit = 50
	// MaxFanout is how many members the author of an event in a larger group sends it to.
	MaxFanout = 8
	// PassOn is how many members a member of a large group passes a fresh event on to, once.
	PassOn = 3
	// AnnounceFanout is how many members with a session of a large group are told at once that an event exists.
	AnnounceFanout = 24
	// EventBurst is how many events one peer may hand us in an instant; more are dropped and come with
	// the sync. EventRate is the refill per second.
	EventBurst = 200
	EventRate  = 20
)

// StubText is what the app shows for an event of a kind this build does not know.
const StubText = "Сообщение из новой версии приложения — обновите приложение"

// Net sends a message to an account; *chat.Service does (Send), tests use a queue.
type Net interface {
	Send(ctx context.Context, to [32]byte, m *chatpb.PersonalMessageProto) error
}

// Directory finds the public key of the account behind a node ID.
type Directory interface {
	Pub(ctx context.Context, node [32]byte) ([32]byte, error)
}

// Config configures an Engine.
type Config struct {
	// Jitter draws the pauses of silent members apart; nil: the pauses as they are.
	Jitter func(time.Duration) time.Duration
	// Pub is the account's Ed25519 public key; Sign signs with its private key.
	Pub  [32]byte
	Sign func([]byte) ([]byte, error)
	// Store is the namespace of the log; IDs blinds identifiers in its keys.
	Store store.KV
	IDs   *store.IDs
	// Rules tells the log about groups (founder, roles); nil means direct chats only.
	Rules convlog.GroupRules
	Net   Net
	// Own writes what this device says in a direct chat to the other devices of the account; nil: nobody does.
	Own Own
	Dir Directory
	// Groups resolves a conversation id a peer names to a group we are in.
	Groups func(convlog.ConvID) (convlog.Conv, bool)
	// Members lists the public keys of a group's members.
	Members func(convlog.Conv) [][32]byte
	// SharedGroups lists the groups we and a peer are both in.
	SharedGroups func(peer [32]byte) []convlog.Conv
	// Live says whether a session with the account behind node is up; nil: unknown, and a member of
	// a small group passes nothing on.
	Live func(node [32]byte) bool
	Now  func() time.Time
	// After runs f once d has passed (the announcements and the check wait); nil: the real clock.
	After func(d time.Duration, f func())
	// Letters writes to the members who are away, into their space queues; nil: only Net.
	Letters Letters
	// Joined lists the groups this node is a member of: the rounds go over them.
	Joined func() []convlog.Conv
	// Spawn runs a piece of sending aside; nil: a goroutine.
	Spawn func(f func())
	// CardOf returns the signed card of the anchor (node, handshake key) that this node holds, as its owner signed it;
	// nil: none. It is what a neighbour who asks is answered with (cardask.go).
	CardOf func(node [32]byte, hs []byte) []byte
	// TakeCard verifies the card an answer brought for the anchor (node, hs) and keeps it; false: it is refused.
	TakeCard func(envelope []byte, node [32]byte, hs []byte) bool
	// Waits and Waited tell of a letter with an event that waits for the card of the anchor of the member node: that it
	// began to, and that it stopped, sent or given up (waiting.go).
	Waits  func(node [32]byte, event string)
	Waited func(node [32]byte, event string, sent bool)
}

// Engine moves the events of one account's conversation log.
type Engine struct {
	cfg   Config
	log   *convlog.Log
	self  types.PeerID
	now   func() time.Time
	limit *ratelimit.Keyed[[32]byte]
	// wide bounds the changes of members carried to everybody, by author
	wide *ratelimit.Keyed[[32]byte]

	mu      sync.Mutex
	told    sync.Mutex                // orders Waits before Waited (waiting.go)
	byNode  map[[32]byte][32]byte     // node ID -> public key, as far as learned
	byID    map[types.PeerID][32]byte // peer id -> public key
	passed  map[string]bool           // events already passed on, bounded
	greeted map[[32]byte]time.Time    // the last comparison a session with the account started
	news    newsState                 // announcements and the check of active groups
	jitter  func(time.Duration) time.Duration
	rounds  roundState    // the comparisons by the clock (rounds.go)
	aside   chan struct{} // bounds the letters being sent aside (letters.go)
	waiting []func()      // letters that wait for a place there
	stopped bool          // Stop was called: nothing is checked or repeated
	cardq   cardAsks      // the questions to the neighbours for a card (cardask.go)
	parked  parkedLetters // letters that wait for the card of the anchor of their member (waiting.go)
}

// New opens the log.
func New(cfg Config) (*Engine, error) {
	if cfg.Store == nil || cfg.IDs == nil || cfg.Sign == nil || cfg.Net == nil || cfg.Dir == nil {
		return nil, errors.New("convsync: Store, IDs, Sign, Net and Dir are required")
	}
	e := &Engine{
		cfg: cfg, now: cfg.Now,
		byNode: map[[32]byte][32]byte{}, byID: map[types.PeerID][32]byte{}, passed: map[string]bool{},
		greeted: map[[32]byte]time.Time{},
		news:    newNewsState(),
		jitter:  cfg.Jitter,
		rounds:  newRoundState(),
		aside:   make(chan struct{}, asideSends),
		limit:   ratelimit.NewKeyed[[32]byte](EventRate, EventBurst, 4096),
		wide:    ratelimit.NewKeyed[[32]byte](wideRate, wideBurst, 4096),
		cardq:   newCardAsks(),
	}
	if e.now == nil {
		e.now = time.Now
	}
	e.log = convlog.New(&kvStorage{kv: cfg.Store, ids: cfg.IDs}, cfg.Pub[:], cfg.Sign)
	e.log.SetClock(cfg.Now) // events are dated, and a pushed pixel judged, by the node's clock
	if cfg.Letters == nil {
		e.log.SetSizeLimits(carried(fieldConvSync), carried(fieldConvEvent))
	} else {
		e.log.SetSizeLimits(inLetter(fieldConvSync), inLetter(fieldConvEvent))
	}
	if cfg.Rules != nil {
		e.log.SetGroupRules(cfg.Rules)
	}
	e.self = e.log.Self()
	return e, nil
}

// Log is the conversation log.
func (e *Engine) Log() *convlog.Log { return e.log }

// NodeOf is the node ID of an account key: SHA-256 of its akey (a tag byte and the key).
func NodeOf(pub [32]byte) [32]byte { return keys.New(keys.Ed25519, pub[:]).ID() }

func peerIDOf(pub [32]byte) types.PeerID { return types.PeerPubKeyToID(types.PeerPublicKey(pub)) }

// learn remembers the public key of an account.
func (e *Engine) learn(pub [32]byte) {
	e.mu.Lock()
	e.byNode[NodeOf(pub)] = pub
	e.byID[peerIDOf(pub)] = pub
	e.mu.Unlock()
}

// PubOfPeer is the account key behind a peer id of a conversation, as far as this engine has met
// it.
func (e *Engine) PubOfPeer(peer types.PeerID) ([32]byte, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	pub, ok := e.byID[peer]
	return pub, ok
}

// DM is the direct conversation with an account.
func (e *Engine) DM(peer [32]byte) convlog.Conv {
	e.learn(peer)
	return convlog.DM(e.self, peerIDOf(peer))
}

// recipients lists the accounts an event of c goes to, without ourselves.
func (e *Engine) recipients(c convlog.Conv) [][32]byte {
	var out [][32]byte
	if c.Kind == convlog.KindDM {
		e.mu.Lock()
		pub, ok := e.byID[c.Peer]
		e.mu.Unlock()
		if ok {
			out = append(out, pub)
		}
		return out
	}
	if e.cfg.Members == nil {
		return nil
	}
	for _, pub := range e.cfg.Members(c) {
		if pub != e.cfg.Pub {
			e.learn(pub)
			out = append(out, pub)
		}
	}
	return out
}

// pick chooses n of the list at random.
func pick(list [][32]byte, n int) [][32]byte {
	out := append([][32]byte(nil), list...)
	for i := len(out) - 1; i > 0; i-- {
		j, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			break
		}
		out[i], out[int(j.Int64())] = out[int(j.Int64())], out[i]
	}
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// pickLive chooses n of the list at random, those with a session before the others.
func (e *Engine) pickLive(list [][32]byte, n int) [][32]byte {
	var here, away [][32]byte
	for _, pub := range list {
		if e.live(NodeOf(pub)) {
			here = append(here, pub)
		} else {
			away = append(away, pub)
		}
	}
	out := pick(here, n)
	return append(out, pick(away, n-len(out))...)
}

// Publish sends an event this account appended to the others of the conversation: all of them, or at
// most MaxFanout of a large group; the other members of it who are online are told that it exists,
// and ask for it (services.md §11.1).
func (e *Engine) Publish(ctx context.Context, c convlog.Conv, raw []byte) error {
	e.markActive(c)
	e.repeatNews(c, raw, true)
	if c.Kind == convlog.KindDM && e.cfg.Own != nil {
		e.copyOwn(c, raw)
	}
	members := e.recipients(c)
	pm := &chatpb.PersonalMessageProto{ConvEvent: raw}
	if c.Kind == convlog.KindGroup && e.cfg.Letters != nil && len(members) <= MailLimit {
		// those who are away get it into their queues; the others as without letters
		members = e.writeAway(c, members, pm)
	}
	if c.Kind != convlog.KindGroup || len(members) <= MeshLimit {
		return e.sendAll(ctx, members, pm)
	}
	to := e.pickLive(members, MaxFanout)
	err := e.sendAll(ctx, to, pm)
	skip := map[[32]byte]bool{}
	for _, pub := range to {
		skip[pub] = true
	}
	e.announce(c, raw, members, skip)
	return err
}

// sendAll sends one message to several accounts; it fails only when it reached none of them.
func (e *Engine) sendAll(ctx context.Context, to [][32]byte, pm *chatpb.PersonalMessageProto) error {
	var last error
	ok := len(to) == 0
	for _, pub := range to {
		if err := e.send(ctx, NodeOf(pub), pm); err != nil {
			last = err
			continue
		}
		ok = true
	}
	if !ok {
		return last
	}
	return nil
}

// pubOf finds the key of the account behind a node ID.
func (e *Engine) pubOf(ctx context.Context, node [32]byte) ([32]byte, bool) {
	e.mu.Lock()
	pub, ok := e.byNode[node]
	e.mu.Unlock()
	if ok {
		return pub, true
	}
	pub, err := e.cfg.Dir.Pub(ctx, node)
	if err != nil || NodeOf(pub) != node {
		return [32]byte{}, false
	}
	e.learn(pub)
	return pub, true
}

func (e *Engine) resolver() convlog.Resolver {
	if e.cfg.Groups == nil {
		return nil
	}
	return func(id convlog.ConvID) (convlog.Conv, bool) { return e.cfg.Groups(id) }
}

// Receive takes a message from the account behind node: a log event or a sync message. It reports
// whether the message was one of those.
func (e *Engine) Receive(ctx context.Context, from [32]byte, pm *chatpb.PersonalMessageProto) bool {
	taken, _ := e.Take(ctx, from, pm)
	return taken
}

// Take is Receive that also tells when an event could not be written down (convlog.ErrStore): the
// message is to be handed over again. What the log refuses is done with, and what a sync message
// brought the next sync brings again.
func (e *Engine) Take(ctx context.Context, from [32]byte, pm *chatpb.PersonalMessageProto) (bool, error) {
	switch {
	case len(pm.GetConvEvent()) > 0:
		return true, e.onEvent(ctx, from, pm.GetConvEvent())
	case len(pm.GetConvSync()) > 0:
		e.onSync(ctx, from, pm.GetConvSync())
		return true, nil
	}
	return false, nil
}

// onEvent returns an error only for an event that could not be written down.
func (e *Engine) onEvent(ctx context.Context, from [32]byte, raw []byte) error {
	if !e.limit.AllowAt(from, 1, e.now()) {
		return nil // too many at once; the sync brings what was dropped
	}
	pub, ok := e.pubOf(ctx, from)
	if !ok {
		return nil
	}
	fromID := peerIDOf(pub)
	cid, ok := convlog.PeekConv(raw)
	if !ok {
		return nil
	}
	var c convlog.Conv
	switch {
	case convlog.DMConv(e.self, fromID) == cid:
		c = convlog.DM(e.self, fromID)
	case e.cfg.Groups != nil:
		if c, ok = e.cfg.Groups(cid); !ok || c.Kind != convlog.KindGroup {
			return nil
		}
	default:
		return nil
	}
	_, fresh, err := e.log.Ingest(c, raw)
	if c.Kind == convlog.KindGroup && err == nil {
		e.exchanged(c, pub) // any letter of a member ends the waiting for its answer
	}
	switch {
	case errors.Is(err, convlog.ErrStore):
		return err
	case errors.Is(err, convlog.ErrNotParticipant) || errors.Is(err, convlog.ErrForbidden):
		// not taken as it came: what allows it may not have reached us yet; ask the sender
		if c.Kind != convlog.KindGroup {
			e.askSync(ctx, from, c, nil)
		} else if e.banned(c, pub) {
			// a banned account is told nothing, and not asked: the question names what we hold
		} else if undo, ok := e.mayAsk(c, pub, false); ok {
			e.askSync(ctx, from, c, undo)
		}
	case err == nil && fresh && c.Kind == convlog.KindGroup:
		e.markActive(c)
		// taken from a push: what a comparison brings, as after an announcement, does not come here
		e.repeatNews(c, raw, false)
		e.passOn(ctx, c, from, raw)
	}
	return nil
}

// banned says whether the log of the group bans the account now.
func (e *Engine) banned(c convlog.Conv, pub [32]byte) bool {
	id := peerIDOf(pub)
	return slices.ContainsFunc(e.log.Banned(c), func(b convlog.GroupBan) bool { return b.Peer == id })
}

// stays says whether the account behind node is a member of the group by its log.
func (e *Engine) stays(ctx context.Context, c convlog.Conv, node [32]byte) bool {
	pub, ok := e.pubOf(ctx, node)
	return ok && e.log.Participant(c, peerIDOf(pub))
}

// wideBurst is how many changes of the members of one author are carried to everybody in an
// instant, and wideRate how many more a second: enough for a space people join, not for a stream.
const (
	wideBurst = 20
	wideRate  = 0.2
)

// passOnNews is how old, by its own clock, an event a small group passes on may be: a history
// handed over or caught up with is not news.
const passOnNews = 5 * time.Minute

// passOn gives a fresh event on, once, to a few other members, so that it reaches everybody in a
// few hops instead of waiting for the sync. In a large group they are any of the members. In a small
// group the author sends to everybody but may not reach everybody: a member who holds a session with
// others carries news to a few of them (drafts/reach-card.md §7.1). A change of the members that
// comes from its own author goes to all of them: who just joined knows nobody there but the one who
// let it in, so that one is the only one who can tell the others. And it compares logs with that
// author: what happened between the history the newcomer was handed and its join, other joins among
// it, was sent to the members of that moment, and the newcomer was not one of them yet.
func (e *Engine) passOn(ctx context.Context, c convlog.Conv, from [32]byte, raw []byte) {
	members := e.recipients(c)
	if len(members) <= MeshLimit && e.cfg.Live == nil {
		return
	}
	var author []byte
	change := false
	if ev, _, err := convlog.Decode(raw); err == nil {
		author = ev.Author
		change = ev.Kind == convlog.KindMember && len(ev.Author) == 32 && NodeOf([32]byte(ev.Author)) == from
		if len(members) <= MeshLimit {
			if age := e.now().Sub(time.UnixMilli(ev.TsMs)); age > passOnNews || age < -passOnNews {
				return
			}
		}
	}
	sum := sha256.Sum256(raw)
	key := string(sum[:])
	e.mu.Lock()
	if e.passed[key] {
		e.mu.Unlock()
		return
	}
	if len(e.passed) > 4096 {
		e.passed = map[string]bool{}
	}
	e.passed[key] = true
	e.mu.Unlock()
	small := len(members) <= MeshLimit
	var others [][32]byte
	for _, m := range members {
		node := NodeOf(m)
		if node == from || bytes.Equal(m[:], author) || small && !e.cfg.Live(node) {
			continue
		}
		others = append(others, m)
	}
	// the one who left by this very event is told nothing more
	switch {
	case small && change && e.stays(ctx, c, from) && e.wide.AllowAt(from, 1, e.now()):
		e.greet(ctx, c, from)
	case small:
		others = pick(others, PassOn)
	default:
		others = e.pickLive(others, PassOn) // who is away would only fill a queue
	}
	if !small && len(author) == 32 && NodeOf([32]byte(author)) == from {
		// a first receiver: it took the event from its author, and announces it once
		skip := map[[32]byte]bool{}
		for _, pub := range others {
			skip[pub] = true
		}
		e.announce(c, raw, members, skip)
	}
	if len(others) == 0 {
		return
	}
	_ = e.sendAll(ctx, others, &chatpb.PersonalMessageProto{ConvEvent: e.log.Shareable(c, raw)})
}

// Compare brings the logs of one conversation of this node and of another member together, both
// ways: it asks for what this node lacks, and tells its digest, so that the member asks for what it
// lacks. A member that does not count this node a participant yet answers nothing.
func (e *Engine) Compare(ctx context.Context, c convlog.Conv, pub [32]byte) error {
	e.compare(ctx, c, pub, nil)
	return nil
}

// compare is Compare; unsent is called when the request did not leave.
func (e *Engine) compare(ctx context.Context, c convlog.Conv, pub [32]byte, unsent func()) {
	e.learn(pub)
	node := NodeOf(pub)
	e.askSync(ctx, node, c, unsent)
	if !e.log.Large(c) {
		e.greet(ctx, c, node) // a large log is asked by its Hello, which tells the member what we hold too
	}
}

// greet tells the account behind node the digest of one conversation: it asks for what it lacks.
func (e *Engine) greet(ctx context.Context, c convlog.Conv, node [32]byte) {
	m := e.log.Hello([]convlog.Conv{c})
	b, err := convlog.EncodeSync(m)
	if err != nil {
		return
	}
	dlSync("out", node, m, len(b))
	_ = e.route(ctx, c, node, &chatpb.PersonalMessageProto{ConvSync: b}, nil) // in the journal
}

// helloGap is the least time between two comparisons that sessions with one member start.
const helloGap = time.Minute

// PeerUp tells the engine that a session with an account came up. With a member of a shared group
// the two compare their logs, so that what one missed comes whoever wrote it; a session that comes
// and goes starts it at most once a minute.
func (e *Engine) PeerUp(ctx context.Context, peer [32]byte) {
	if e.cfg.SharedGroups == nil || len(e.cfg.SharedGroups(peer)) == 0 {
		return
	}
	now := e.now()
	e.mu.Lock()
	if last, ok := e.greeted[peer]; ok && now.Sub(last) < helloGap {
		e.mu.Unlock()
		return
	}
	if len(e.greeted) > 4096 {
		e.greeted = map[[32]byte]time.Time{}
	}
	e.greeted[peer] = now
	e.mu.Unlock()
	_ = e.Hello(ctx, peer)
}

// askSync asks the account behind node for what we lack in c; unsent, when not nil, is called when
// the request did not leave.
func (e *Engine) askSync(ctx context.Context, node [32]byte, c convlog.Conv, unsent func()) {
	m := e.log.Ask(c)
	b, err := convlog.EncodeSync(m)
	if err == nil {
		dlSync("out", node, m, len(b))
		err = e.route(ctx, c, node, &chatpb.PersonalMessageProto{ConvSync: b}, unsent) // in the journal
	}
	if err != nil && unsent != nil {
		unsent()
	}
}

func (e *Engine) onSync(ctx context.Context, from [32]byte, raw []byte) {
	pub, ok := e.pubOf(ctx, from)
	if !ok {
		return
	}
	m, err := convlog.DecodeSync(raw)
	if err != nil {
		return
	}
	dlSync("in", from, m, len(raw))
	if a := m.GetCardAsk(); a != nil {
		e.onCardAsk(ctx, from, pub, a)
		return
	}
	if a := m.GetCardAnswer(); a != nil {
		e.onCardAnswer(from, a)
		return
	}
	e.heard(m, pub)
	// an announcement (the older form of IHave names only numbers, and the log answers it)
	if ih := m.GetIhave(); ih != nil && (len(ih.Event) > 0 || len(ih.Heads) > 0 || len(ih.Have) == 0) {
		e.onNews(from, pub, ih)
		return
	}
	var page convlog.Conv
	var before []byte
	if ev := m.GetEvents(); ev != nil && e.cfg.Groups != nil && len(ev.Conv) == len(page.ID) {
		if c, ok := e.cfg.Groups(convlog.ConvID(ev.Conv)); ok {
			page, before = c, e.log.Digest(c)
		}
	}
	defer func() {
		if before != nil && !bytes.Equal(before, e.log.Digest(page)) {
			e.markActive(page) // events came by sync
			e.pageTaken(page, pub)
		}
	}()
	// the log answers only a participant of the conversation asked about, and says nothing to anybody
	// else: a conversation we are not in and one the asker is not in look the same
	replies := e.log.HandleSync(peerIDOf(pub), m, e.resolver())
	if same, ok := e.nothingNew(from, pub, m, replies); ok {
		replies = append(replies, same)
	}
	for _, reply := range replies {
		b, err := convlog.EncodeSync(reply)
		if err != nil {
			continue
		}
		dlSync("out", from, reply, len(b))
		pm := &chatpb.PersonalMessageProto{ConvSync: b}
		if c, ok := e.groupOf(reply); ok {
			_ = e.route(ctx, c, from, pm, nil) // in the journal
		} else {
			_ = e.send(ctx, from, pm)
		}
	}
}

// Hello opens a sync with a peer for the conversations both are in.
func (e *Engine) Hello(ctx context.Context, peer [32]byte) error {
	convs := []convlog.Conv{e.DM(peer)}
	if e.cfg.SharedGroups != nil {
		convs = append(convs, e.cfg.SharedGroups(peer)...)
	}
	m := e.log.Hello(convs)
	b, err := convlog.EncodeSync(m)
	if err != nil {
		return err
	}
	dlSync("out", NodeOf(peer), m, len(b))
	return e.send(ctx, NodeOf(peer), &chatpb.PersonalMessageProto{ConvSync: b})
}

// Stub is an event of a kind this build does not know: stored, synced and passed on, shown as a stub.
type Stub struct {
	ID      convlog.EventID
	Author  [32]byte
	Kind    uint32
	TsMs    int64
	Text    string
	lamport uint64
}

// Stubs lists the events of c whose kind this build does not know, in log order. The log keeps them
// (and counts them in its version vector and digest) but has no view of them.
func (e *Engine) Stubs(c convlog.Conv) []Stub {
	var out []Stub
	for _, raw := range e.log.Export(c, 64<<20) {
		ev, id, err := convlog.Decode(raw)
		if err != nil || convlog.KnownKind(ev.Kind) || !e.log.Accepted(c, id) {
			continue // known, or refused: nobody sees a stub of what the author had no right to write
		}
		var author [32]byte
		copy(author[:], ev.Author)
		out = append(out, Stub{ID: id, Author: author, Kind: ev.Kind, TsMs: ev.TsMs, Text: StubText, lamport: ev.Lamport})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].lamport != out[j].lamport {
			return out[i].lamport < out[j].lamport
		}
		return out[i].ID.String() < out[j].ID.String()
	})
	return out
}
