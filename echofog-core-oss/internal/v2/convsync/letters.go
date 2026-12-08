package convsync

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"slices"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"google.golang.org/protobuf/encoding/protowire"
)

// The mail of a space: a member with no session gets the events and the comparisons of a space as a
// letter into its queue for that space, by the records of the space log. No session and no contact is
// needed.

// Letters sends a letter into the space queue of a member; *chat.Service does.
type Letters interface {
	SendMember(ctx context.Context, to chat.MemberAddress, m *chatpb.PersonalMessageProto) error
}

const (
	// MailLimit is the group size up to which an author writes an event to every member who is away;
	// in a larger one the comparisons bring it.
	MailLimit = 100
	// asideSends bounds the letters being sent aside; past it the caller sends and so waits.
	asideSends = 16
	// maxWaiting bounds the letters of events that wait for a place aside; past it the
	// comparisons bring the event.
	maxWaiting = 1024
)

var errLettersWait = errors.New("convsync: too many letters wait")

// inLetter says whether a message of the log whose body in the given field is n bytes long travels both
// by chat/2 and in a letter to a member.
func inLetter(field protowire.Number) func(n int) bool {
	chatTakes := carried(field)
	return func(n int) bool {
		return chatTakes(n) && protowire.SizeTag(fieldID)+protowire.SizeBytes(messageIDText)+
			protowire.SizeTag(field)+protowire.SizeBytes(n) <= chatpb.MaxLetterContent
	}
}

func (e *Engine) live(node [32]byte) bool { return e.cfg.Live != nil && e.cfg.Live(node) }

// addresses are where letters reach the members of a group, by its log.
func (e *Engine) addresses(c convlog.Conv) map[[32]byte]chat.MemberAddress {
	out := map[[32]byte]chat.MemberAddress{}
	if c.Kind != convlog.KindGroup || e.cfg.Letters == nil {
		return out
	}
	kems := e.log.MemberKEMKeys(c)
	now := e.now()
	reaches := e.log.Reaches(c)
	cards := neighbourCards(reaches)
	for pub, r := range reaches {
		q := r.Queue
		if q == nil || len(r.SealKey) == 0 || len(kems[pub]) == 0 || len(q.Anchor) != 32 || len(q.Queue) != 16 || int64(q.NotAfter) <= now.Unix() {
			continue
		}
		a := chat.MemberAddress{Node: NodeOf(pub), SealKey: r.SealKey, KEM: kems[pub]}
		first := chat.MailTarget{Relay: [32]byte(q.Anchor), Queue: [16]byte(q.Queue), NotAfter: unixTime(q.NotAfter)}
		for _, m := range r.Anchors {
			if bytes.Equal(m.Node, q.Anchor) {
				first.HS, first.Offered = m.HS, offeredCard(m, cards)
			}
		}
		a.Queues = []chat.MailTarget{first}
		// a queue used on two anchors has the same ID on both (services.md 4.2.1)
		for _, m := range r.Anchors {
			if len(m.Node) == 32 && [32]byte(m.Node) != first.Relay {
				second := first
				second.Relay, second.HS, second.Offered = [32]byte(m.Node), m.HS, offeredCard(m, cards)
				a.Queues = append(a.Queues, second)
			}
		}
		out[pub] = a
	}
	return out
}

// MemberAddressOf is where a letter reaches the member with this key, by the log of any space shared with it
// (chat.MemberAddresser).
func (e *Engine) MemberAddressOf(pub [32]byte) (chat.MemberAddress, bool) {
	if e.cfg.SharedGroups == nil {
		return chat.MemberAddress{}, false
	}
	for _, c := range e.cfg.SharedGroups(pub) {
		if a, ok := e.addresses(c)[pub]; ok {
			return a, true
		}
	}
	return chat.MemberAddress{}, false
}

// spawn runs f aside; with no place free the caller runs it and so waits.
func (e *Engine) spawn(f func()) {
	if e.cfg.Spawn != nil {
		e.cfg.Spawn(f)
		return
	}
	select {
	case e.aside <- struct{}{}:
		go e.runAside(f)
	default:
		f()
	}
}

// later runs f aside and never in the caller: with no place free it waits for one. false: too many
// wait already.
func (e *Engine) later(f func()) bool {
	if e.cfg.Spawn != nil {
		e.cfg.Spawn(f)
		return true
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	select {
	case e.aside <- struct{}{}:
		go e.runAside(f)
	default:
		if len(e.waiting) >= maxWaiting {
			return false
		}
		e.waiting = append(e.waiting, f)
	}
	return true
}

// runAside runs f in a place aside, then what waits for one, and frees the place.
func (e *Engine) runAside(f func()) {
	for {
		f()
		e.mu.Lock()
		if len(e.waiting) == 0 {
			<-e.aside
			e.mu.Unlock()
			return
		}
		f = e.waiting[0]
		e.waiting = e.waiting[1:]
		e.mu.Unlock()
	}
}

// sendLetter writes pm into the queue of a member. A letter to a member whose anchor has no card here waits (see
// waiting.go); what is not taken otherwise is written to the journal.
func (e *Engine) sendLetter(c convlog.Conv, to chat.MemberAddress, pm *chatpb.PersonalMessageProto, unsent func()) {
	ctx, cancel := context.WithTimeout(context.Background(), letterTimeout)
	defer cancel()
	if err := e.cfg.Letters.SendMember(ctx, to, pm); err != nil {
		if errors.Is(err, chat.ErrAnchorUnknown) && e.park(c, to.Node, pm, unsent) {
			e.askCards(c, to)
			return
		}
		LogUnsent(to.Node, pm, err)
		if unsent != nil {
			unsent()
		}
	}
}

// letter sends pm to the queue of a member, aside.
func (e *Engine) letter(c convlog.Conv, to chat.MemberAddress, pm *chatpb.PersonalMessageProto, unsent func()) {
	e.spawn(func() { e.sendLetter(c, to, pm, unsent) })
}

// route sends a message about the group c to the account behind node: over its session while it has
// one, into its queue for the space while it has none, and by chat/2 when the log names no queue. A
// letter is sent aside: unsent, when not nil, is called should no anchor take it.
func (e *Engine) route(ctx context.Context, c convlog.Conv, node [32]byte, pm *chatpb.PersonalMessageProto, unsent func()) error {
	if c.Kind == convlog.KindGroup && e.cfg.Letters != nil && !e.live(node) {
		if pub, ok := e.pubOf(ctx, node); ok {
			if to, ok := e.addresses(c)[pub]; ok {
				e.letter(c, to, pm, unsent)
				return nil
			}
		}
	}
	return e.send(ctx, node, pm)
}

// writeAway writes pm into the queues of the members who have no session and returns the others.
func (e *Engine) writeAway(c convlog.Conv, members [][32]byte, pm *chatpb.PersonalMessageProto) [][32]byte {
	book := e.addresses(c)
	var rest [][32]byte
	for _, pub := range members {
		if to, ok := book[pub]; ok && !e.live(to.Node) {
			if !e.later(func() { e.sendLetter(c, to, pm, nil) }) {
				LogUnsent(to.Node, pm, errLettersWait)
			}
		} else {
			rest = append(rest, pub)
		}
	}
	return rest
}

// nothingNew is the answer to a request that came by mail and found nothing: an empty page, so that
// the one who asked does not wait, and knows that we are here. Over a session silence costs nothing.
func (e *Engine) nothingNew(from, pub [32]byte, m *convlog.Sync, replies []*convlog.Sync) (*convlog.Sync, bool) {
	w := m.GetWant()
	if len(replies) > 0 || w == nil || len(w.From)+len(w.To) > 0 || e.cfg.Letters == nil || e.live(from) {
		// a part of a large log: it was asked after the Hello that already showed us here
		return nil, false
	}
	c, ok := e.groupOf(m)
	if !ok || !e.log.Participant(c, peerIDOf(pub)) {
		return nil, false // a conversation we are not in and one the asker is not in look the same
	}
	return &convlog.Sync{M: &convlog.Sync_Events{Events: &convlog.Events{Conv: append([]byte(nil), c.ID[:]...)}}}, true
}

// groupOf is the group a message of a comparison is about, when it is about one.
func (e *Engine) groupOf(m *convlog.Sync) (convlog.Conv, bool) {
	ids := convsOf(m)
	if len(ids) != 1 || e.cfg.Groups == nil || len(ids[0]) != len(convlog.ConvID{}) {
		return convlog.Conv{}, false
	}
	c, ok := e.cfg.Groups(convlog.ConvID(ids[0]))
	return c, ok && c.Kind == convlog.KindGroup
}

// convsOf are the conversations a message of a comparison names.
func convsOf(m *convlog.Sync) [][]byte {
	switch {
	case m.GetHello() != nil:
		var out [][]byte
		for _, it := range m.GetHello().GetItems() {
			out = append(out, it.GetConv())
		}
		return out
	case m.GetWant() != nil:
		return [][]byte{m.GetWant().GetConv()}
	case m.GetEvents() != nil:
		return [][]byte{m.GetEvents().GetConv()}
	case m.GetIhave() != nil:
		return [][]byte{m.GetIhave().GetConv()}
	case m.GetCardAsk() != nil:
		return [][]byte{m.GetCardAsk().GetConv()}
	case m.GetCardAnswer() != nil:
		return [][]byte{m.GetCardAnswer().GetConv()}
	}
	return nil
}

// Member says whether the account with this key shares a space with this node.
func (e *Engine) Member(pub [32]byte) bool {
	return pub != e.cfg.Pub && e.cfg.SharedGroups != nil && len(e.cfg.SharedGroups(pub)) > 0
}

// Admits says whether a letter of a member may carry m: an event or a comparison of spaces shared with
// it, and of nothing else, a direct chat among that.
func (e *Engine) Admits(pub [32]byte, m *chatpb.PersonalMessageProto) bool {
	if !e.Member(pub) {
		return false
	}
	var ids [][]byte
	if raw := m.GetConvEvent(); len(raw) > 0 {
		cid, ok := convlog.PeekConv(raw)
		if !ok {
			return false
		}
		ids = [][]byte{cid[:]}
	} else if raw := m.GetConvSync(); len(raw) > 0 {
		s, err := convlog.DecodeSync(raw)
		if err != nil {
			return false
		}
		if s.GetCardAsk() != nil || s.GetCardAnswer() != nil {
			return false // a card is asked of a neighbour over a session, never in a letter
		}
		ids = convsOf(s)
	}
	if len(ids) == 0 {
		return false
	}
	shared := e.cfg.SharedGroups(pub)
	for _, id := range ids {
		if !slices.ContainsFunc(shared, func(c convlog.Conv) bool { return string(c.ID[:]) == string(id) }) {
			return false
		}
	}
	e.learn(pub)
	return true
}

// TakeMember takes what a letter of a member carries.
func (e *Engine) TakeMember(ctx context.Context, pub [32]byte, m *chatpb.PersonalMessageProto) error {
	if !e.Admits(pub, m) {
		return nil
	}
	e.Heard(ctx, pub)
	_, err := e.Take(ctx, NodeOf(pub), m)
	return err
}

// Reach looks for a newer address of the account behind node in the spaces shared with it: their logs
// are compared, and the account is asked for its address in its queue for one of them.
func (e *Engine) Reach(ctx context.Context, node [32]byte) {
	pub, ok := e.pubOf(ctx, node)
	if !ok || e.cfg.Letters == nil || e.cfg.SharedGroups == nil {
		return
	}
	asked := false
	for _, c := range e.cfg.SharedGroups(pub) {
		e.syncNow(c, roundBack)
		if to, ok := e.addresses(c)[pub]; ok && !asked {
			nonce := make([]byte, chatpb.AddressNonceLen)
			_, _ = rand.Read(nonce) // crypto/rand does not fail
			e.letter(c, to, &chatpb.PersonalMessageProto{Control: &chatpb.Control{
				Kind: &chatpb.Control_AddressRequest{AddressRequest: &chatpb.AddressRequest{Nonce: nonce}}}}, nil)
			asked = true
		}
	}
}
