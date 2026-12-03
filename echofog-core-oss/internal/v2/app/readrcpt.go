package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// "Read" in a direct chat (READ-RCPT-1) goes as the chat/2 control Control.read: a Receipt naming messages by
// their chat/2 ids, in the same sealed envelope as the delivery receipt. The reader names the newest message of
// the peer it has read up to; the author takes it, and the delivered ones before it, as read. At most one
// receipt a chat goes in readPause, with the latest position. With the setting off nothing is sent and what
// others read is neither taken nor shown. Only contacts that are not blocked are told or heard.

// StateRead is the state of an own message the peer has read.
const StateRead = "read"

const (
	readPause = 2 * time.Second
	// maxCarriers bounds the received messages whose chat/2 ids are kept for one contact.
	maxCarriers = 64
	// readPages pages of readPage messages are walked back from the newest.
	readPages = 5
	readPage  = 200

	carrierPrefix = "rr/" // carrierPrefix+peer: carriers
	noReceiptsKey = "st/noreceipts"
)

// carriers are the received events of one contact with the chat/2 messages that brought them, and the position
// (Lamport) the contact was last told.
type carriers struct {
	Seen []carrier `json:"seen,omitempty"`
	Told uint64    `json:"told,omitempty"`
}

type carrier struct {
	Event string `json:"e"`
	Msg   []byte `json:"m"`
}

type readReceipts struct {
	mu    sync.Mutex // the stored carriers and the fields below
	peers map[[32]byte]*readOut
	gen   int // raised by Stop: a timer armed before it does nothing
}

// readOut is what goes to one contact: the position waiting to be told and the pause since the last receipt.
type readOut struct {
	want []byte
	pos  uint64
	last time.Time
	stop func() // cancels the armed timer; nil: none
}

// ReadReceipts reports whether read receipts are sent and shown; on unless turned off.
func (a *App) ReadReceipts() bool {
	v, err := a.cfg.Store.Get([]byte(noReceiptsKey))
	return err != nil || len(v) == 0
}

// SetReadReceipts turns sending and showing of read receipts on or off.
func (a *App) SetReadReceipts(on bool) error {
	if on {
		return a.cfg.Store.Delete([]byte(noReceiptsKey))
	}
	return a.cfg.Store.Put([]byte(noReceiptsKey), []byte{1})
}

func (a *App) loadCarriersLocked(peer [32]byte) (c carriers) {
	if v, err := a.cfg.Store.Get([]byte(carrierPrefix + hex.EncodeToString(peer[:]))); err == nil {
		_ = json.Unmarshal(v, &c)
	}
	return c
}

func (a *App) saveCarriersLocked(peer [32]byte, c carriers) {
	if v, err := json.Marshal(c); err == nil {
		_ = a.cfg.Store.Put([]byte(carrierPrefix+hex.EncodeToString(peer[:])), v)
	}
}

// noteCarrier remembers which chat/2 message of a contact brought an event of the direct chat.
func (a *App) noteCarrier(from [32]byte, pm *chatpb.PersonalMessageProto) {
	raw := pm.GetConvEvent()
	if len(raw) == 0 || a.contactOK(from) != nil {
		return
	}
	id, err := hex.DecodeString(pm.GetId())
	if err != nil || len(id) != 16 {
		return
	}
	if cid, ok := convlog.PeekConv(raw); !ok || a.isGroupConv(cid) {
		return
	}
	_, eid, err := convlog.Decode(raw)
	if err != nil {
		return
	}
	a.rr.mu.Lock()
	defer a.rr.mu.Unlock()
	c := a.loadCarriersLocked(from)
	c.Seen = append(c.Seen, carrier{eid.String(), id})
	if n := len(c.Seen) - maxCarriers; n > 0 {
		c.Seen = c.Seen[n:]
	}
	a.saveCarriersLocked(from, c)
}

// walkBack calls fn for the messages of the chat, newest first, until it says stop.
func walkBack(l *convlog.Log, c convlog.Conv, fn func(convlog.Message) (stop bool)) {
	cursor := ""
	for range readPages {
		msgs, next, err := l.History(c, cursor, readPage)
		if err != nil {
			return
		}
		for _, m := range msgs {
			if fn(m) {
				return
			}
		}
		if next == "" {
			return
		}
		cursor = next
	}
}

// tellRead tells the peer of a direct chat that it was read up to upTo: now, or when the pause is over.
func (a *App) tellRead(c convlog.Conv, peer [32]byte, upTo convlog.EventID) {
	if a.cfg.Chat == nil || !a.ReadReceipts() {
		return
	}
	cv, err := a.convs()
	if err != nil {
		return
	}
	at, ok := cv.Log().Message(c, upTo)
	if !ok {
		return
	}
	a.rr.mu.Lock()
	rec := a.loadCarriersLocked(peer)
	a.rr.mu.Unlock()
	known := make(map[string][]byte, len(rec.Seen))
	for _, s := range rec.Seen {
		known[s.Event] = s.Msg
	}
	var id []byte
	var pos uint64
	walkBack(cv.Log(), c, func(m convlog.Message) bool {
		if m.Mine || m.Lamport > at.Lamport || known[m.ID] == nil {
			return false
		}
		id, pos = known[m.ID], m.Lamport
		return true
	})
	if id == nil {
		return
	}

	a.rr.mu.Lock()
	if a.rr.peers == nil {
		a.rr.peers = map[[32]byte]*readOut{}
	}
	p := a.rr.peers[peer]
	if p == nil {
		p = &readOut{}
		a.rr.peers[peer] = p
	}
	if pos <= max(p.pos, a.loadCarriersLocked(peer).Told) {
		a.rr.mu.Unlock()
		return
	}
	p.want, p.pos = id, pos
	if p.stop != nil { // the timer takes the newest position
		a.rr.mu.Unlock()
		return
	}
	if wait := readPause - a.nowT().Sub(p.last); !p.last.IsZero() && wait > 0 {
		gen := a.rr.gen
		p.stop = a.readAfter(wait, func() { a.sendRead(peer, gen) })
		a.rr.mu.Unlock()
		return
	}
	gen := a.rr.gen
	a.rr.mu.Unlock()
	a.sendRead(peer, gen)
}

func (a *App) readAfter(d time.Duration, fn func()) (stop func()) {
	if a.cfg.ReadAfter != nil {
		return a.cfg.ReadAfter(d, fn)
	}
	t := time.AfterFunc(d, fn)
	return func() { t.Stop() }
}

// sendRead sends the waiting position of a contact, unless Stop came since it was armed.
func (a *App) sendRead(peer [32]byte, gen int) {
	allowed := a.ReadReceipts() && a.contactOK(peer) == nil
	a.rr.mu.Lock()
	p := a.rr.peers[peer]
	if gen != a.rr.gen || p == nil || p.want == nil {
		a.rr.mu.Unlock()
		return
	}
	id, pos := p.want, p.pos
	p.want, p.stop = nil, nil
	if !allowed {
		p.pos = 0
		a.rr.mu.Unlock()
		return
	}
	p.last = a.nowT()
	a.rr.mu.Unlock()
	_, err := a.cfg.Chat.Send(context.Background(), peer, &chatpb.PersonalMessageProto{Control: &chatpb.Control{
		Kind: &chatpb.Control_Read{Read: &chatpb.Receipt{Ids: [][]byte{id}}}}})
	a.rr.mu.Lock()
	defer a.rr.mu.Unlock()
	if err != nil {
		if p.pos == pos {
			p.pos = 0 // not told: the next reading tries again
		}
		return
	}
	rec := a.loadCarriersLocked(peer)
	rec.Told = max(rec.Told, pos)
	a.saveCarriersLocked(peer, rec)
}

// stopReads drops the receipts that wait for their pause to end.
func (a *App) stopReads() {
	a.rr.mu.Lock()
	defer a.rr.mu.Unlock()
	a.rr.gen++
	for _, p := range a.rr.peers {
		if p.stop != nil {
			p.stop()
		}
	}
	a.rr.peers = nil
}

// onRead takes a read receipt: the named own messages of the direct chat with that very account (a name of
// anything else is not found there), and the delivered own messages before them, are read.
func (a *App) onRead(ctx context.Context, from [32]byte, ids [][]byte) {
	st, ok := a.cfg.States.(*ChatStates)
	if !ok || len(ids) > chatpb.MaxReceiptIDs || !a.ReadReceipts() || a.contactOK(from) != nil {
		return
	}
	var events []string
	for _, raw := range ids {
		if len(raw) != 16 {
			continue
		}
		if ev, ok := st.eventOf([16]byte(raw)); ok {
			events = append(events, ev)
		}
	}
	if len(events) == 0 {
		return
	}
	c, err := a.resolve(ctx, ChatRef{Kind: KindDM, ID: hex.EncodeToString(from[:])}, false)
	if err != nil {
		return
	}
	cv, _ := a.convs()
	var upTo uint64
	named := map[string]bool{}
	for _, ev := range events {
		eid, err := convlog.ParseEventID(ev)
		if err != nil {
			continue
		}
		if m, ok := cv.Log().Message(c, eid); ok && m.Mine {
			named[m.ID] = true
			upTo = max(upTo, m.Lamport)
		}
	}
	if len(named) == 0 {
		return // not a message: an edit or a reaction
	}
	var changed []convlog.Message
	walkBack(cv.Log(), c, func(m convlog.Message) bool {
		if !m.Mine || m.Legacy || m.Lamport > upTo {
			return false
		}
		if s, ok := st.StateOf(m.ID); ok && (named[m.ID] || s == StateDelivered) && st.markRead(m.ID) {
			changed = append(changed, m)
		}
		return false
	})
	if len(changed) == 0 {
		return
	}
	for i := len(changed) - 1; i >= 0; i-- { // oldest first
		a.publishState(from, changed[i].ID, StateRead)
	}
	a.showStates(c, changed)
}

// showStates tells the subscribers of the chat that the states of own messages changed.
func (a *App) showStates(c convlog.Conv, msgs []convlog.Message) {
	cv, _ := a.convs()
	meta, ok := cv.Log().Meta(c)
	if !ok {
		return
	}
	e, ok := a.entry(c, meta)
	if !ok {
		return
	}
	a.publishChat(ConvChange{Ref: e.Ref, Conversation: e, Messages: a.dress(msgs)})
}

// MessageState is a new delivery state of an own message and the account it went to.
type MessageState struct {
	Peer      [32]byte
	ID, State string
}

// SubscribeStates calls fn whenever the delivery state of an own message changes, until cancel is called.
func (a *App) SubscribeStates(fn func(MessageState)) (cancel func()) {
	a.chats.mu.Lock()
	defer a.chats.mu.Unlock()
	if a.chats.states == nil {
		a.chats.states = map[int]func(MessageState){}
	}
	a.chats.next++
	id := a.chats.next
	a.chats.states[id] = fn
	return func() {
		a.chats.mu.Lock()
		defer a.chats.mu.Unlock()
		delete(a.chats.states, id)
	}
}

// publishState gives a new state of an own message to the subscribers.
func (a *App) publishState(peer [32]byte, id, state string) {
	a.chats.mu.Lock()
	subs := make([]func(MessageState), 0, len(a.chats.states))
	for _, f := range a.chats.states {
		subs = append(subs, f)
	}
	a.chats.mu.Unlock()
	for _, f := range subs {
		f(MessageState{Peer: peer, ID: id, State: state})
	}
}
