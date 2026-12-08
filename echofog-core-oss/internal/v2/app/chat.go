package app

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/internal/v2/store"
	"github.com/echofog/echofog-core/pkg/api/types"
)

var (
	// ErrNoChat reports a chat reference that names nothing this node has.
	ErrNoChat = errors.New("app: unknown chat")
	// ErrChatOff reports a chat call on an app built without a conversation engine.
	ErrChatOff = errors.New("app: chat is not available")
	// ErrBadMessage reports a message id that is not one.
	ErrBadMessage = errors.New("app: bad message id")
	// ErrEmptyMessage reports a message with no text.
	ErrEmptyMessage = errors.New("app: empty message")
	// ErrMessageTooLong reports a message over MaxMessageText bytes.
	ErrMessageTooLong = errors.New("app: message is too long")
)

// MaxMessageText bounds the text of one message (the log takes events up to 64 KiB).
const MaxMessageText = 16 << 10

// Delivery states of an own message, the same words the v1 chat screen knows.
const (
	StateOffline   = "offline"   // waits for a way to the recipient
	StateRelayed   = "relayed"   // a mailbox took it
	StateDelivered = "delivered" // the recipient's device confirmed it
	StateExpired   = "expired"   // given up
	StateStale     = "stale"     // no known address of the recipient takes it
	StateAwaiting  = "awaiting"  // a letter waits until the address of a recipient is known
)

// Chat kinds of a ChatRef.
const (
	KindDM    = convlog.KindDM
	KindGroup = convlog.KindGroup
)

// ChatRef names a chat: Kind "dm" (ID is the contact's hex node ID) or "group" (ID is the group
// ID); Channel is a group's channel, "" for the main one.
type ChatRef struct {
	Kind    string
	ID      string
	Channel string
}

// ConvEntry is one line of the chat list.
type ConvEntry struct {
	Ref        ChatRef
	Conv       string
	Last       *convlog.Message
	LastTS     int64
	Unread     int
	MutedUntil int64 // unix seconds; 0: not silenced
	Mentions   int   // unread messages that name me (apart from Unread)
	Request    bool  // a stranger's chat
	Asks       bool  // a message request waits (see asks)
	ByLink     bool  // it came by the public link
	// HidesPresence: the other side of a direct chat asks not to be shown as online or last seen
	HidesPresence bool
	Upgraded      bool
	// Restoring: the chat's record was damaged and it is still being computed again.
	Restoring bool
	Kind      string // "direct" or "group"
	Name      string
	PeerID    string
	// Avatar is the picture of the other side of a direct chat that is not a contact yet: its profile in a
	// space both are in (member-profile.md).
	Avatar []byte
	// Description and Photo are a group's: the current ones of its log.
	Description string
	Photo       []byte
	Online      bool
	Blocked     bool
	hidden      bool // not shown in the list of chats
}

// ChatPage is one page of a chat or a thread.
type ChatPage struct {
	Messages []convlog.Message
	Next     string
}

// SendReq is a message to send.
type SendReq struct {
	Text    string
	ReplyTo string
	Thread  string
	// Metadata is the optional JSON block attached to the message (a drawing, see
	// docs/protocol/v2/doodles.md). An empty value means none.
	Metadata string
	// Mentions are the hex node IDs the message names; MentionAll names everybody (needs the right).
	Mentions   []string
	MentionAll bool
}

// ConvChange is pushed when a chat changes.
type ConvChange struct {
	Ref          ChatRef
	Conversation ConvEntry
	Messages     []convlog.Message
	Reload       bool
	Rev          uint64
	// Fresh are the ids of the messages in Messages that are new to the reader: not an edit, a reaction, a
	// pin or a reply to an older one.
	Fresh []string
	// Prefs: another device of the account changed the silence or the rule of this chat; read them again.
	Prefs bool
}

// Convs is the part of *convsync.Engine the chat uses.
type Convs interface {
	Log() *convlog.Log
	DM(peer [32]byte) convlog.Conv
	PubOfPeer(peer types.PeerID) ([32]byte, bool)
	Publish(ctx context.Context, c convlog.Conv, raw []byte) error
}

// StateSource tells the delivery state of an own event; *ChatStates is the usual one.
type StateSource interface {
	StateOf(eventID string) (string, bool)
}

// SendNet is the sending side of chat/2 (*chat.Service): it returns the message id its status is
// reported under.
type SendNet interface {
	Send(ctx context.Context, to [32]byte, m *chatpb.PersonalMessageProto) ([16]byte, error)
}

const maxTracked = 8192

// ChatStates keeps the delivery state of the events this node sent through chat/2. It is bounded:
// the oldest records go first.
type ChatStates struct {
	// Why, when set, tells why a chat/2 message is stale or given up.
	Why func(msg [16]byte) string
	// Saved, when set, is how the chat service holds a chat/2 message: its state and the reason.
	Saved func(msg [16]byte) (chat.State, string, bool)
	why   map[string]string // event id -> why it is stale or given up
	// awaiting: event id -> how many of its letters wait for the address of a recipient
	awaiting map[string]int

	mu    sync.Mutex
	byMsg map[[16]byte]string   // chat/2 message id -> event id
	to    map[[16]byte][32]byte // chat/2 message id -> the account it went to
	msgs  map[string][][16]byte // event id -> the chat/2 messages that carried it
	state map[string]string     // event id -> state
	order []string
	kv    store.KV // the marks outlive the process (chatstates_store.go); nil: memory only
	seq   uint64
	// watch are the listeners of the states, one list for all: the window and the phone
	watch map[int]stateListener
	next  int
}

// stateListener hears of a new state of an own event and of the account the event went to.
type stateListener func(peer [32]byte, event, state string)

// Watch calls fn when the state of an event this node sent moves on, "read" included (with read receipts
// turned off none is taken, so none is told). fn runs on the goroutine that brought the news and must not
// block.
func (s *ChatStates) Watch(fn func(event, state string)) (cancel func()) {
	return s.listen(func(_ [32]byte, event, state string) { fn(event, state) })
}

// listen is Watch with the account the event went to.
func (s *ChatStates) listen(fn stateListener) (cancel func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.watch == nil {
		s.watch = map[int]stateListener{}
	}
	s.next++
	id := s.next
	s.watch[id] = fn
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.watch, id)
	}
}

// tellLocked returns the call that gives a new state to the listeners; make it after mu is released.
func (s *ChatStates) tellLocked(peer [32]byte, event, state string) (tell func()) {
	fns := make([]stateListener, 0, len(s.watch))
	for _, f := range s.watch {
		fns = append(fns, f)
	}
	return func() {
		for _, f := range fns {
			f(peer, event, state)
		}
	}
}

// NewChatStates returns an empty tracker.
func NewChatStates() *ChatStates {
	return &ChatStates{byMsg: map[[16]byte]string{}, to: map[[16]byte][32]byte{}, msgs: map[string][][16]byte{}, state: map[string]string{}}
}

// Wrap gives the conversation engine a Net that sends through n and remembers which chat/2 message
// carries which event.
func (s *ChatStates) Wrap(n SendNet) convsync.Net { return trackNet{s: s, n: n} }

type trackNet struct {
	s *ChatStates
	n SendNet
}

// SpaceSendNet is a SendNet with the short way for news of spaces; *chat.Service has it.
type SpaceSendNet interface {
	SendNet
	SendSpace(ctx context.Context, to [32]byte, m *chatpb.PersonalMessageProto) ([16]byte, error)
}

func (t trackNet) Send(ctx context.Context, to [32]byte, m *chatpb.PersonalMessageProto) error {
	return t.track(ctx, to, m, t.n.Send)
}

// SendSpace implements convsync.SpaceNet; over a SendNet without the short way it is Send.
func (t trackNet) SendSpace(ctx context.Context, to [32]byte, m *chatpb.PersonalMessageProto) error {
	if short, ok := t.n.(SpaceSendNet); ok {
		return t.track(ctx, to, m, short.SendSpace)
	}
	return t.Send(ctx, to, m)
}

func (t trackNet) track(ctx context.Context, to [32]byte, m *chatpb.PersonalMessageProto,
	send func(context.Context, [32]byte, *chatpb.PersonalMessageProto) ([16]byte, error)) error {
	id, err := send(ctx, to, m)
	if err != nil {
		return err
	}
	if raw := m.GetConvEvent(); len(raw) > 0 {
		if _, eid, derr := convlog.Decode(raw); derr == nil {
			t.s.sent(id, to, eid.String())
		}
	}
	return nil
}

func (s *ChatStates) note(msg [16]byte, event string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noteLocked(msg, event)
}

// sent notes a message that went to an account and saves it: its receipts find the event after a
// restart too.
func (s *ChatStates) sent(msg [16]byte, to [32]byte, event string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noteLocked(msg, event)
	s.to[msg] = to
	s.persistSentLocked(msg, to, event)
}

func (s *ChatStates) noteLocked(msg [16]byte, event string) {
	if _, seen := s.state[event]; !seen {
		s.addLocked(event, StateOffline)
	}
	s.byMsg[msg] = event
	s.msgs[event] = append(s.msgs[event], msg)
	for len(s.msgs[event]) > maxSends { // sent again and again: the oldest sends go
		s.dropMsgLocked(s.msgs[event][0])
		s.msgs[event] = s.msgs[event][1:]
	}
}

// addLocked starts tracking an event; beyond the bound the oldest one goes.
func (s *ChatStates) addLocked(event, state string) {
	s.order = append(s.order, event)
	s.state[event] = state
	for len(s.order) > maxTracked {
		old := s.order[0]
		s.order = s.order[1:]
		for _, m := range s.msgs[old] {
			s.dropMsgLocked(m)
		}
		delete(s.msgs, old)
		delete(s.state, old)
		delete(s.why, old)
		delete(s.awaiting, old)
		s.forgetLocked(old)
	}
}

func (s *ChatStates) dropMsgLocked(msg [16]byte) {
	delete(s.byMsg, msg)
	delete(s.to, msg)
	s.forgetSentLocked(msg)
}

// eventOf is the event the chat/2 message msg carried.
func (s *ChatStates) eventOf(msg [16]byte) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ev, ok := s.byMsg[msg]
	return ev, ok
}

// markRead records that peer read an event and tells the listeners; false: nothing changed.
func (s *ChatStates) markRead(event string, peer [32]byte) bool {
	s.mu.Lock()
	cur, ok := s.state[event]
	if !ok || cur == StateRead {
		s.mu.Unlock()
		return false
	}
	if cur != StateDelivered {
		s.persistLocked(event)
	}
	s.state[event] = StateRead
	s.persistReadLocked(event)
	tell := s.tellLocked(peer, event, StateRead)
	s.mu.Unlock()
	tell()
	return true
}

// StateOf is the state of an event, if this node sent it.
func (s *ChatStates) StateOf(eventID string) (string, bool) {
	s.mu.Lock()
	st, ok := s.state[eventID]
	var msgs [][16]byte
	if st == StateOffline && s.Saved != nil {
		msgs = slices.Clone(s.msgs[eventID])
	}
	s.mu.Unlock()
	if len(msgs) == 0 {
		return st, ok
	}
	// queued as far as the marks go, which keep less than the outbox does over a restart
	s.restore(msgs)
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok = s.state[eventID]
	return st, ok
}

// ReasonOf is why an event of ours still waits or was given up; empty for one that is on its way.
func (s *ChatStates) ReasonOf(event string) string {
	s.mu.Lock()
	st, kept, saved := s.state[event], s.why[event], s.Saved
	msgs := slices.Clone(s.msgs[event])
	s.mu.Unlock()
	if st != StateOffline && st != StateStale && st != StateExpired {
		return ""
	}
	if saved != nil {
		// of the letters of the event, one that is held as the event is shown
		want := map[string]chat.State{StateOffline: chat.StateWaiting, StateStale: chat.StateStale, StateExpired: chat.StateFailed}[st]
		for _, msg := range msgs {
			held, why, ok := saved(msg) // asks the chat service: outside our lock
			if ok && held == want && why != "" {
				return why
			}
		}
	}
	return kept
}

// reasonIn asks states that can tell a reason.
func reasonIn(states any, event string) string {
	if r, ok := states.(interface{ ReasonOf(string) string }); ok {
		return r.ReasonOf(event)
	}
	return ""
}

// restoreRank orders what the letters of one event are held as: the first of it is the state of the
// event. A delivered one marks it, as when it happens; else one that waits leaves it queued.
var restoreRank = map[chat.State]int{
	chat.StateDelivered: 1, chat.StateWaiting: 2, chat.StateMailbox: 3, chat.StateStale: 4, chat.StateFailed: 5,
}

// restore takes the one state the chat service holds for the letters of an event and tells it, once,
// with its reason.
func (s *ChatStates) restore(msgs [][16]byte) {
	var (
		msg  [16]byte
		held chat.State
		why  string
		rank int
	)
	for _, m := range msgs {
		st, w, ok := s.Saved(m) // asks the chat service: before our lock
		if r := restoreRank[st]; ok && r != 0 && (rank == 0 || r < rank) {
			msg, held, why, rank = m, st, w, r
		}
	}
	if rank == 0 {
		return
	}
	s.mu.Lock()
	ev, v, changed := s.statusLocked(msg, held)
	if !changed {
		s.mu.Unlock()
		return
	}
	if s.why == nil {
		s.why = map[string]string{}
	}
	s.why[ev] = why
	tell := s.tellLocked(s.to[msg], ev, v)
	s.mu.Unlock()
	tell()
}

// OnStatus takes a status change of a chat/2 message. A delivered message never goes back.
func (s *ChatStates) OnStatus(id [16]byte, st chat.State) {
	why := ""
	if s.Why != nil && (st == chat.StateStale || st == chat.StateFailed) {
		why = s.Why(id) // asks the chat service: before our lock
	}
	s.mu.Lock()
	ev, v, changed := s.statusLocked(id, st)
	if !changed {
		s.mu.Unlock()
		return
	}
	if s.why == nil {
		s.why = map[string]string{}
	}
	s.why[ev] = why
	tell := s.tellLocked(s.to[id], ev, v)
	s.mu.Unlock()
	tell()
}

// statusLocked applies a status to the event of a message; changed: the event has a new state v.
func (s *ChatStates) statusLocked(id [16]byte, st chat.State) (ev, v string, changed bool) {
	ev, ok := s.byMsg[id]
	if !ok {
		return
	}
	switch st {
	case chat.StateWaiting:
		v = StateOffline
	case chat.StateMailbox:
		v = StateRelayed
	case chat.StateDelivered:
		v = StateDelivered
	case chat.StateFailed:
		v = StateExpired
	case chat.StateStale:
		v = StateStale
	default:
		return
	}
	cur := s.state[ev]
	if cur == v || cur == StateDelivered || cur == StateRead || (cur == StateRelayed || cur == StateAwaiting) && v == StateOffline {
		return // delivered does not go back; a message in a mailbox does not go back to waiting
	}
	s.state[ev] = v
	if v == StateDelivered {
		s.persistLocked(ev)
	}
	return ev, v, true
}

// chatState holds the subscribers of chat changes.
type chatState struct {
	mu   sync.Mutex
	subs map[int]func(ConvChange)
	next int
	prof profileState // the sending of the own profile (profile.go)
}

func (a *App) convs() (Convs, error) {
	if a.cfg.Convs == nil {
		return nil, ErrChatOff
	}
	return a.cfg.Convs, nil
}

func nodeBytes(s string) ([32]byte, bool) {
	var n [32]byte
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 32 {
		return n, false
	}
	copy(n[:], b)
	return n, true
}

// resolve turns a reference into a conversation. write is true for calls that send: they need a
// contact who is not blocked.
func (a *App) resolve(ctx context.Context, ref ChatRef, write bool) (convlog.Conv, error) {
	cv, err := a.convs()
	if err != nil {
		return convlog.Conv{}, err
	}
	if ref.Kind == KindGroup {
		c, err := a.resolveGroup(cv, ref)
		if err == nil && write && cv.Log().Closed(c) {
			return convlog.Conv{}, ErrGroupClosed
		}
		if err == nil && write && a.awaitsOwnJoin(cv, c) {
			// the roster of an earlier stay makes the group read as open, and what is written now would be
			// cut off when the removal that ended that stay arrives: wait for the join of this link
			return convlog.Conv{}, ErrPendingAdmission
		}
		return c, err
	}
	if ref.Kind != KindDM {
		return convlog.Conv{}, ErrNoChat
	}
	node, ok := nodeBytes(ref.ID)
	if !ok {
		return convlog.Conv{}, ErrNoChat
	}
	if write {
		a.cmu.Lock()
		r, lerr := a.loadContact(ref.ID)
		a.cmu.Unlock()
		switch {
		case lerr != nil:
			return convlog.Conv{}, ErrNoContact
		case r.Blocked:
			return convlog.Conv{}, ErrBlocked
		}
	}
	if a.cfg.PubOf == nil {
		return convlog.Conv{}, ErrNoChat
	}
	pub, err := a.cfg.PubOf(ctx, node)
	if err != nil || convsync.NodeOf(pub) != node {
		return convlog.Conv{}, ErrNoChat
	}
	c := cv.DM(pub)
	a.savePub(c.Peer, pub)
	if err := cv.Log().Open(c); err != nil {
		return convlog.Conv{}, err
	}
	return c, nil
}

func parseEvent(s string) (convlog.EventID, error) {
	if s == "" {
		return convlog.EventID{}, nil
	}
	id, err := convlog.ParseEventID(s)
	if err != nil {
		return convlog.EventID{}, ErrBadMessage
	}
	return id, nil
}

func requireEvent(s string) (convlog.EventID, error) {
	id, err := parseEvent(s)
	if err == nil && id.IsZero() {
		err = ErrBadMessage
	}
	return id, err
}

// dress fills in the delivery state of own messages.
func (a *App) dress(msgs []convlog.Message) []convlog.Message {
	for i := range msgs {
		if !msgs[i].Mine || msgs[i].Legacy {
			continue
		}
		if a.cfg.States != nil {
			if s, ok := a.cfg.States.StateOf(msgs[i].ID); ok {
				if s == StateRead && !a.ReadReceipts() {
					s = StateDelivered // with the setting off, what others read is not shown either
				}
				msgs[i].State = s
				msgs[i].Reason = reasonIn(a.cfg.States, msgs[i].ID)
				continue
			}
		}
		// sent in an earlier run: nothing here says it arrived, and "delivered" is never guessed
		msgs[i].State = StateOffline
	}
	return msgs
}

const peerPrefix = "cp/"

func (a *App) savedPub(p types.PeerID) ([32]byte, bool) {
	v, err := a.cfg.Store.Get([]byte(peerPrefix + hex.EncodeToString(p[:])))
	if err != nil || len(v) != 32 {
		return [32]byte{}, false
	}
	return [32]byte(v), true
}

func (a *App) savePub(p types.PeerID, pub [32]byte) {
	_ = a.cfg.Store.Put([]byte(peerPrefix+hex.EncodeToString(p[:])), pub[:])
}

// refOf names the chat of a conversation; the node of a direct chat is found through the engine
// or the keys saved from earlier runs.
func (a *App) refOf(c convlog.Conv) (ChatRef, bool) {
	if c.Kind == KindGroup {
		return ChatRef{Kind: KindGroup, ID: c.Group}, true
	}
	cv, err := a.convs()
	if err != nil {
		return ChatRef{}, false
	}
	pub, ok := cv.PubOfPeer(c.Peer)
	if ok {
		a.savePub(c.Peer, pub)
	} else if pub, ok = a.savedPub(c.Peer); !ok {
		return ChatRef{}, false
	}
	n := convsync.NodeOf(pub)
	return ChatRef{Kind: KindDM, ID: hex.EncodeToString(n[:])}, true
}

func (a *App) entry(c convlog.Conv, meta convlog.Meta) (ConvEntry, bool) {
	ref, ok := a.refOf(c)
	if !ok {
		return ConvEntry{}, false
	}
	e := ConvEntry{Ref: ref, Conv: meta.Conv, LastTS: meta.LastTS, Unread: meta.UnreadAll(), Mentions: meta.MentionsAll(), Upgraded: true, Restoring: meta.Restoring}
	cv, _ := a.convs()
	if p, err := a.prefs(); err == nil {
		e.MutedUntil = a.mutedUntil(p, c.ID, "")
	}
	if meta.LastID != "" {
		if id, err := convlog.ParseEventID(meta.LastID); err == nil {
			if m, ok := cv.Log().Message(c, id); ok {
				m = a.dress([]convlog.Message{m})[0]
				e.Last = &m
			}
		}
	}
	if c.Kind == KindDM {
		e.Kind = "direct"
		e.PeerID = ref.ID
		e.Name = ref.ID
		a.cmu.Lock()
		r, err := a.loadContact(ref.ID)
		a.cmu.Unlock()
		e.Request = err != nil
		e.Asks = errors.Is(err, ErrNoContact) && asks(cv.Log(), c)
		e.ByLink = e.Asks && a.byLink(ref.ID)
		// a blocked node that is no contact: its chat is kept, but not listed until the block is lifted
		if errors.Is(err, ErrBlocked) {
			e.Blocked, e.hidden = true, true
		}
		if err == nil {
			e.Blocked = r.Blocked
			e.Name = r.Alias
			if p, ok := a.profileOf(ref.ID); ok { // its own name stands while it was given none here
				if r.Alias == defaultAlias(ref.ID) && p.Name != "" {
					e.Name = p.Name
				}
				e.Avatar = p.Avatar
				if p.Hides {
					e.HidesPresence = true
				}
			}
			if node, ok := nodeBytes(ref.ID); ok {
				e.Online = !e.HidesPresence && a.Connected(types.PeerID(node))
			}
		} else if name, avatar := a.spaceProfile(c.Peer); name != "" {
			e.Name, e.Avatar = name, avatar
		}
	} else {
		e.Kind = "group"
		if a.cfg.Groups == nil {
			return ConvEntry{}, false
		}
		r, ok := a.cfg.Groups.rec(c.Group)
		if !ok {
			return ConvEntry{}, false
		}
		e.Name, e.Description = groupAbout(cv, c, r)
		e.Photo = cv.Log().GroupPhoto(c)
	}
	return e, true
}

// Conversations lists the chats, the newest first; a contact nobody has written to yet is among them,
// after those that hold messages.
func (a *App) Conversations() ([]ConvEntry, error) {
	cv, err := a.convs()
	if err != nil {
		return nil, err
	}
	metas, err := cv.Log().Conversations()
	if err != nil {
		return nil, err
	}
	var out []ConvEntry
	listed := map[string]bool{} // the nodes of the direct chats above
	for _, m := range metas {
		c, ok := convOfMeta(m)
		if !ok {
			continue
		}
		if e, ok := a.entry(c, m); ok && !e.hidden {
			out = append(out, e)
			if c.Kind == KindDM {
				listed[e.Ref.ID] = true
			}
		}
	}
	contacts, err := a.Contacts()
	if err != nil {
		return nil, err
	}
	for _, ct := range contacts {
		if ct.Blocked || listed[ct.Node] {
			continue
		}
		if e, ok := a.emptyDM(ct); ok {
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].LastTS > out[j].LastTS })
	return out, nil
}

// emptyDM is the row of a contact whose chat holds nothing yet. It names no conversation: that is
// derived from the account key, which listing the chats does not go looking for.
func (a *App) emptyDM(ct Contact) (ConvEntry, bool) {
	node, ok := nodeBytes(ct.Node)
	if !ok {
		return ConvEntry{}, false
	}
	hides := a.ContactHidesPresence(ct.Node)
	return ConvEntry{
		Ref: ChatRef{Kind: KindDM, ID: ct.Node}, Kind: "direct", PeerID: ct.Node, Name: ct.Alias,
		Online: !hides && a.Connected(types.PeerID(node)), HidesPresence: hides, Upgraded: true,
	}, true
}

func convOfMeta(m convlog.Meta) (convlog.Conv, bool) {
	id, err := convlog.ParseConvID(m.Conv)
	if err != nil {
		return convlog.Conv{}, false
	}
	switch m.Kind {
	case convlog.KindDM:
		raw, err := hex.DecodeString(m.Peer)
		if err != nil || len(raw) != len(types.PeerID{}) {
			return convlog.Conv{}, false
		}
		var peer types.PeerID
		copy(peer[:], raw)
		return convlog.Conv{ID: id, Kind: convlog.KindDM, Peer: peer}, true
	case convlog.KindGroup:
		return convlog.Conv{ID: id, Kind: convlog.KindGroup, Group: m.Group}, true
	}
	return convlog.Conv{}, false
}

// ChatHistory returns a page of a chat, newest message first.
func (a *App) ChatHistory(ctx context.Context, ref ChatRef, cursor string, limit int) (ChatPage, error) {
	c, err := a.resolve(ctx, ref, false)
	if err != nil {
		return ChatPage{}, a.pendingErr(ref, err)
	}
	if cursor == "" {
		a.spaceOpened(c)
	}
	cv, _ := a.convs()
	msgs, next, err := cv.Log().HistoryIn(c, ref.Channel, cursor, limit)
	if err != nil {
		return ChatPage{}, err
	}
	return ChatPage{Messages: a.dress(msgs), Next: next}, nil
}

// ChatThread returns a page of the thread under root, oldest first.
func (a *App) ChatThread(ctx context.Context, ref ChatRef, root, cursor string, limit int) (ChatPage, error) {
	c, err := a.resolve(ctx, ref, false)
	if err != nil {
		return ChatPage{}, err
	}
	rid, err := requireEvent(root)
	if err != nil {
		return ChatPage{}, err
	}
	cv, _ := a.convs()
	msgs, next, err := cv.Log().Thread(c, rid, cursor, limit)
	if err != nil {
		return ChatPage{}, err
	}
	return ChatPage{Messages: a.dress(msgs), Next: next}, nil
}

// ChatPins returns the pinned messages of a chat, the latest pinned first.
func (a *App) ChatPins(ctx context.Context, ref ChatRef) ([]convlog.Message, error) {
	c, err := a.resolve(ctx, ref, false)
	if err != nil {
		return nil, a.pendingErr(ref, err)
	}
	cv, _ := a.convs()
	msgs, err := cv.Log().Pins(c)
	return a.dress(msgs), err
}

// ChatMessage returns one message.
func (a *App) ChatMessage(ctx context.Context, ref ChatRef, id string) (convlog.Message, error) {
	c, err := a.resolve(ctx, ref, false)
	if err != nil {
		return convlog.Message{}, err
	}
	eid, err := requireEvent(id)
	if err != nil {
		return convlog.Message{}, err
	}
	cv, _ := a.convs()
	m, ok := cv.Log().Message(c, eid)
	if !ok {
		return convlog.Message{}, convlog.ErrNotFound
	}
	return a.dress([]convlog.Message{m})[0], nil
}

// ChatSend sends a message: plain, an answer to another (ReplyTo) or a comment in a thread.
func (a *App) ChatSend(ctx context.Context, ref ChatRef, req SendReq) (convlog.Message, error) {
	if strings.TrimSpace(req.Text) != "" && len(req.Text) <= MaxMessageText {
		if err := a.answerRequest(ref); err != nil {
			return convlog.Message{}, err
		}
	}
	c, err := a.resolve(ctx, ref, true)
	if err != nil {
		return convlog.Message{}, err
	}
	switch {
	case strings.TrimSpace(req.Text) == "":
		return convlog.Message{}, ErrEmptyMessage
	case len(req.Text) > MaxMessageText:
		return convlog.Message{}, ErrMessageTooLong
	}
	if err := a.checkPhoneSend(ctx, ref, req); err != nil {
		return convlog.Message{}, err
	}
	reply, err := parseEvent(req.ReplyTo)
	if err != nil {
		return convlog.Message{}, err
	}
	thread, err := parseEvent(req.Thread)
	if err != nil {
		return convlog.Message{}, err
	}
	cv, _ := a.convs()
	if thread.IsZero() {
		if err := a.slowWait(cv, c, ref.Channel); err != nil {
			return convlog.Message{}, err
		}
	}
	var raw []byte
	var id convlog.EventID
	if len(req.Mentions) > 0 || req.MentionAll {
		var m convlog.Mentions
		if m, err = a.mentionsOf(ctx, req); err != nil {
			return convlog.Message{}, err
		}
		raw, id, err = cv.Log().AppendMessageMentioningMeta(c, ref.Channel, req.Text, m, req.Metadata, reply, thread)
	} else {
		raw, id, err = cv.Log().AppendMessageIn(c, ref.Channel, req.Text, 0, req.Metadata, reply, thread)
	}
	if err != nil {
		return convlog.Message{}, err
	}
	a.reachFirst(ctx, c, raw)
	sendErr := cv.Publish(ctx, c, raw)
	m, _ := cv.Log().Message(c, id)
	return a.dress([]convlog.Message{m})[0], sendErr
}

func (a *App) chatOp(ctx context.Context, ref ChatRef, target string, do func(*convlog.Log, convlog.Conv, convlog.EventID) ([]byte, error)) error {
	c, err := a.resolve(ctx, ref, true)
	if err != nil {
		return err
	}
	tid, err := requireEvent(target)
	if err != nil {
		return err
	}
	cv, _ := a.convs()
	raw, err := do(cv.Log(), c, tid)
	if err != nil {
		return err
	}
	a.reachFirst(ctx, c, raw)
	return cv.Publish(ctx, c, raw)
}

// ChatEdit replaces the text of an own message.
func (a *App) ChatEdit(ctx context.Context, ref ChatRef, id, text string) error {
	if strings.TrimSpace(text) == "" {
		return ErrEmptyMessage
	}
	if len(text) > MaxMessageText {
		return ErrMessageTooLong
	}
	return a.chatOp(ctx, ref, id, func(l *convlog.Log, c convlog.Conv, t convlog.EventID) ([]byte, error) {
		raw, _, err := l.AppendEdit(c, t, text)
		return raw, err
	})
}

// ChatDelete deletes a message for everyone.
func (a *App) ChatDelete(ctx context.Context, ref ChatRef, id string) error {
	return a.chatOp(ctx, ref, id, func(l *convlog.Log, c convlog.Conv, t convlog.EventID) ([]byte, error) {
		raw, _, err := l.AppendDelete(c, t)
		return raw, err
	})
}

// ChatReact sets or clears an own reaction.
func (a *App) ChatReact(ctx context.Context, ref ChatRef, id, emoji string, on bool) error {
	return a.chatOp(ctx, ref, id, func(l *convlog.Log, c convlog.Conv, t convlog.EventID) ([]byte, error) {
		raw, _, err := l.AppendReact(c, t, emoji, on)
		return raw, err
	})
}

// PollReq is a new poll (docs/protocol/v2/polls.md).
type PollReq struct {
	Question string
	Options  []string
	Multi    bool
	ClosesAt int64 // unix ms, 0 = open until its author closes it
	ReplyTo  string
	Thread   string
}

// ChatPollSend posts a poll.
func (a *App) ChatPollSend(ctx context.Context, ref ChatRef, req PollReq) (convlog.Message, error) {
	c, err := a.resolve(ctx, ref, true)
	if err != nil {
		return convlog.Message{}, err
	}
	reply, err := parseEvent(req.ReplyTo)
	if err != nil {
		return convlog.Message{}, err
	}
	thread, err := parseEvent(req.Thread)
	if err != nil {
		return convlog.Message{}, err
	}
	cv, _ := a.convs()
	if thread.IsZero() {
		if err := a.slowWait(cv, c, ref.Channel); err != nil {
			return convlog.Message{}, err
		}
	}
	raw, id, err := cv.Log().AppendPoll(c, ref.Channel, convlog.PollSpec{Question: req.Question, Options: req.Options, Multi: req.Multi, ClosesAt: req.ClosesAt}, reply, thread)
	if err != nil {
		return convlog.Message{}, err
	}
	a.reachFirst(ctx, c, raw)
	sendErr := cv.Publish(ctx, c, raw)
	m, _ := cv.Log().Message(c, id)
	return a.dress([]convlog.Message{m})[0], sendErr
}

// ChatPollVote sets my vote on a poll: the indices of the options (none withdraws it).
func (a *App) ChatPollVote(ctx context.Context, ref ChatRef, id string, choices []int) error {
	ch := make([]uint32, 0, len(choices))
	for _, c := range choices {
		if c < 0 || c >= convlog.MaxPollOptions {
			return convlog.ErrBadPoll
		}
		ch = append(ch, uint32(c))
	}
	return a.chatOp(ctx, ref, id, func(l *convlog.Log, c convlog.Conv, t convlog.EventID) ([]byte, error) {
		raw, _, err := l.AppendPollVote(c, t, ch)
		return raw, err
	})
}

// ChatPollClose closes a poll of mine.
func (a *App) ChatPollClose(ctx context.Context, ref ChatRef, id string) error {
	return a.chatOp(ctx, ref, id, func(l *convlog.Log, c convlog.Conv, t convlog.EventID) ([]byte, error) {
		raw, _, err := l.AppendPollClose(c, t)
		return raw, err
	})
}

// ChatPin pins or unpins a message.
func (a *App) ChatPin(ctx context.Context, ref ChatRef, id string, on bool) error {
	return a.chatOp(ctx, ref, id, func(l *convlog.Log, c convlog.Conv, t convlog.EventID) ([]byte, error) {
		raw, _, err := l.AppendPin(c, t, on)
		return raw, err
	})
}

// ChatMarkRead records that the chat was read up to id. In a direct chat the peer is told with a read
// receipt (readrcpt.go).
func (a *App) ChatMarkRead(ctx context.Context, ref ChatRef, id string) error {
	c, err := a.resolve(ctx, ref, false)
	if err != nil {
		return err
	}
	eid, err := requireEvent(id)
	if err != nil {
		return err
	}
	cv, _ := a.convs()
	if err := cv.Log().MarkReadIn(c, ref.Channel, eid); err != nil {
		return err
	}
	if m, ok := cv.Log().Message(c, eid); ok {
		a.sayRead(ref, id, m.Lamport)
	}
	if ref.Kind == KindDM && ref.Channel == "" {
		if node, ok := nodeBytes(ref.ID); ok {
			a.tellRead(c, node, eid)
		}
	}
	return nil
}

// SubscribeChats calls fn for every change of a chat until cancel is called.
func (a *App) SubscribeChats(fn func(ConvChange)) (cancel func()) {
	a.chats.mu.Lock()
	defer a.chats.mu.Unlock()
	if a.chats.subs == nil {
		a.chats.subs = map[int]func(ConvChange){}
	}
	a.chats.next++
	id := a.chats.next
	a.chats.subs[id] = fn
	return func() {
		a.chats.mu.Lock()
		delete(a.chats.subs, id)
		a.chats.mu.Unlock()
	}
}

// onLogChange runs for every change of a log: the group's own business, the file cards of new messages,
// then the subscribers of the chat.
func (a *App) onLogChange(ch convlog.Change) {
	a.dg.onChange(ch, a.nowT())
	a.ph.onChange(ch.Messages, a.nowT().UnixMilli())
	fresh := a.freshOf(ch.Messages)
	if a.cfg.Groups != nil {
		a.onGroupChange(ch)
	}
	if ch.Conv.Kind == KindGroup && len(fresh) > 0 {
		isNew := make(map[string]bool, len(fresh))
		for _, id := range fresh {
			isNew[id] = true
		}
		for _, m := range ch.Messages {
			if isNew[m.ID] {
				a.offerFromEvent(ch.Conv, m)
			}
		}
	}
	a.forgetDeletedFiles(ch)
	a.onVoiceNotes(ch)
	a.onChatChange(ch, fresh)
}

// forgetDeletedFiles removes the received copies of the files of messages that were just deleted, by their author
// here or elsewhere, or by a moderator (SEC-REST-1). Only a file the message's author offered goes. The removal runs
// apart: stopping a download waits for it, and this is called on the goroutine that took the event in.
func (a *App) forgetDeletedFiles(ch convlog.Change) {
	type gone struct{ fid, sender string }
	var drop []gone
	var cv Convs
	for _, m := range ch.Messages {
		if !m.Deleted {
			continue
		}
		if cv == nil {
			if cv, _ = a.convs(); cv == nil {
				return
			}
		}
		fid, ok := cv.Log().DeletedFile(ch.Conv, m.ID)
		if !ok {
			continue
		}
		if sender, ok := a.NodeOfPeer(m.Author); ok {
			drop = append(drop, gone{fid, sender})
		}
	}
	if len(drop) == 0 {
		return
	}
	go func() {
		for _, g := range drop {
			_ = a.ForgetReceivedFile(g.fid, g.sender)
		}
	}()
}

func (a *App) onChatChange(ch convlog.Change, fresh []string) {
	e, ok := a.entry(ch.Conv, ch.Meta)
	if !ok || e.hidden {
		return
	}
	a.autoAcceptBySpace(ch.Conv, e)
	a.publishChat(ConvChange{Ref: e.Ref, Conversation: e, Messages: a.dress(ch.Messages), Reload: ch.Rebuilt || ch.Info || len(ch.Members) > 0, Rev: ch.Rev, Fresh: fresh})
}

// publishChat gives a change of a chat to the subscribers.
func (a *App) publishChat(out ConvChange) {
	a.chats.mu.Lock()
	subs := make([]func(ConvChange), 0, len(a.chats.subs))
	for _, f := range a.chats.subs {
		subs = append(subs, f)
	}
	a.chats.mu.Unlock()
	for _, f := range subs {
		f(out)
	}
}

// awaitsOwnJoin reports whether this node took a link into the group and the join it made with it is
// not in the log yet.
func (a *App) awaitsOwnJoin(cv Convs, c convlog.Conv) bool {
	if a.cfg.Groups == nil {
		return false
	}
	r, ok := a.cfg.Groups.rec(c.Group)
	return ok && r.Via != "" && !cv.Log().JoinedVia(c, cv.Log().Self(), r.Via)
}

// pendingErr says why a group's history is not there: a group we asked to join and were not let into is
// a wait (ErrPendingAdmission), or a wait that is over (ErrAdmissionExpired), not a missing chat.
// Reading it gives nothing either way.
func (a *App) pendingErr(ref ChatRef, err error) error {
	if ref.Kind != KindGroup || a.cfg.Groups == nil || !errors.Is(err, ErrNoChat) {
		return err
	}
	if r, ok := a.cfg.Groups.rec(ref.ID); ok && r.pendingUntil() != 0 {
		if r.waitOver(a.cfg.Clock.Now()) {
			return ErrAdmissionExpired
		}
		return ErrPendingAdmission
	}
	return err
}

// resolveGroup turns a group reference into its conversation. A group this node does not keep, one
// it was never let into and a name that is none look the same: ErrNoChat.
func (a *App) resolveGroup(cv Convs, ref ChatRef) (convlog.Conv, error) {
	if a.cfg.Groups == nil {
		return convlog.Conv{}, ErrNoChat
	}
	if _, ok := a.cfg.Groups.rec(ref.ID); !ok {
		return convlog.Conv{}, ErrNoChat
	}
	c := convlog.Group(ref.ID)
	if err := cv.Log().Open(c); err != nil {
		return convlog.Conv{}, ErrNoChat
	}
	if !cv.Log().Participant(c, cv.Log().Self()) {
		return convlog.Conv{}, ErrNoChat
	}
	return c, nil
}

// Awaits notes that a letter with the event waits for the address of peer. A message that got further for somebody else
// keeps its state.
func (s *ChatStates) Awaits(peer [32]byte, event string) {
	s.mu.Lock()
	if s.awaiting == nil {
		s.awaiting = map[string]int{}
	}
	cur, seen := s.state[event]
	if !seen {
		s.addLocked(event, StateOffline)
		cur = StateOffline
	}
	s.awaiting[event]++
	if cur != StateOffline {
		s.mu.Unlock()
		return
	}
	s.state[event] = StateAwaiting
	tell := s.tellLocked(peer, event, StateAwaiting)
	s.mu.Unlock()
	tell()
}

// Awaited notes the end of such a wait: sent, a mailbox took the letter; not sent, the message is queued again once no
// other letter of it waits.
func (s *ChatStates) Awaited(peer [32]byte, event string, sent bool) {
	s.mu.Lock()
	if s.awaiting[event]--; s.awaiting[event] <= 0 {
		delete(s.awaiting, event)
	}
	cur := s.state[event]
	v := ""
	switch {
	case sent && (cur == StateAwaiting || cur == StateOffline):
		v = StateRelayed
	case !sent && cur == StateAwaiting && s.awaiting[event] == 0:
		v = StateOffline
	}
	if v == "" {
		s.mu.Unlock()
		return
	}
	s.state[event] = v
	tell := s.tellLocked(peer, event, v)
	s.mu.Unlock()
	tell()
}
