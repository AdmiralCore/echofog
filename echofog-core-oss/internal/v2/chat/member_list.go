package chat

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"log/slog"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// The device lists of the members (services.md 4.2.2): a sender puts its list into every letter to a member
// until that member says it holds the list of that seq, and names it by hash afterwards. A receiver that has
// not got a named list leaves the letter with its anchor and asks. The request and the answer carry their
// sender's list whole, so neither waits for anything.
const (
	memberListKey = "mllist:"
	memberLastKey = "mllast:" // the list of the highest seq that came from an account
	// memberListFor is how long a list is kept: no longer than a devices/2 object is valid.
	memberListFor = 30 * 24 * time.Hour
	memberHasKey  = "mlhas:"
	// memberHasFor is how long a confirmation counts: well inside memberListFor, so that the list is sent
	// again before the member drops it.
	memberHasFor = 7 * 24 * time.Hour
	// listConfirmEvery is the least time between two confirmations of one seq to one account.
	listConfirmEvery = 10 * time.Minute
	// A letter waits here for its list for listHold; after that it stays with its anchor.
	listHold = 2 * time.Minute
	// A list is asked for at most listAsks times in listAskDay: again once the sender has written since the
	// last request (not sooner than listAskGap), and after listAskEvery in any case.
	memberAskKey = "mlask:"
	listAsks     = 3
	listAskDay   = 24 * time.Hour
	listAskGap   = 10 * time.Minute
	listAskEvery = 8 * time.Hour
	// listAnswerEvery is the least time between two answers to one account.
	listAnswerEvery = 20 * time.Second
	// A letter whose list is unknown is never acknowledged: nothing proves its sender yet, and a forged one
	// must not cost a real one its life. These bound what is held here to be taken as soon as the list comes.
	maxHeldPerDevice  = 2 // by the key that signed the letter
	maxHeldPerAccount = 8
	maxHeld           = 32
	maxListWaits      = 64 // accounts waited for
)

// ListMail is a letter about device lists that is due: a request for the list with the hash Want, or the
// answer to one (Answer), or a confirmation that the list of seq Has is held.
type ListMail struct {
	Pub    [32]byte
	Want   []byte
	Answer bool
	Has    uint64
}

type sentConfirm struct {
	seq uint64
	at  time.Time
}

// MemberAddresser is a MemberHandler that knows where letters reach a member.
type MemberAddresser interface {
	MemberAddressOf(pub [32]byte) (MemberAddress, bool)
}

type waitingLetter struct {
	envelope     []byte
	device, hash string
	ctx          context.Context
}

type listWait struct {
	pub     [32]byte
	hash    []byte // of the first of the letters
	since   time.Time
	wrote   time.Time // when the newest of the letters lay down on the anchor
	asked   bool
	refused bool // a letter found no place, and the journal says so
	letters []waitingLetter
}

func listID(node [32]byte, hash []byte) string {
	return hex.EncodeToString(node[:]) + hex.EncodeToString(hash)
}

// heldList is the list of account with the hash, nil when this node has not got it.
func (b *MemberInbox) heldList(account keys.AKey, hash []byte) []byte {
	raw, err := b.Seen.Get([]byte(memberListKey + listID(account.ID(), hash)))
	if err != nil {
		return nil
	}
	return raw
}

// mayHold says whether there is a place for one more letter of the device in what w holds.
func (b *MemberInbox) mayHold(w *listWait, device string) bool {
	all, own := 0, 0
	for _, o := range b.waits {
		all += len(o.letters)
		for _, l := range o.letters {
			if l.device == device {
				own++
			}
		}
	}
	return own < maxHeldPerDevice && len(w.letters) < maxHeldPerAccount && all < maxHeld
}

// forged says whether the letter is of a key that is no device of the account: by the newest list held, when
// that list is not older than the one the letter says it is of.
func (b *MemberInbox) forged(missing *chatpb.MissingList) bool {
	raw, err := b.Seen.Get([]byte(memberLastKey + hex.EncodeToString(missing.Account.Key())))
	if err != nil {
		return false
	}
	dl, err := objects.VerifyCarriedDeviceList(raw, b.Now())
	return err == nil && missing.Seq <= dl.Env.Seq && !dl.Contains(missing.Device)
}

// keepLast notes list as the newest of its account.
func (b *MemberInbox) keepLast(list []byte) {
	dl, err := objects.VerifyCarriedDeviceList(list, b.Now())
	if err != nil {
		return
	}
	key := []byte(memberLastKey + hex.EncodeToString(dl.Account.Key()))
	if raw, err := b.Seen.Get(key); err == nil {
		if had, err := objects.VerifyCarriedDeviceList(raw, b.Now()); err == nil && had.Env.Seq > dl.Env.Seq {
			return
		}
	}
	_ = b.Seen.PutTTL(key, list, memberListFor)
}

// await notes a letter whose list is unknown. true: its anchor may drop it, as it is of nobody known or of
// no device of its account. Any other letter of a member stays with its anchor, held here too while there is a
// place.
func (b *MemberInbox) await(ctx context.Context, envelope []byte, missing *chatpb.MissingList) (ack bool) {
	var pub [32]byte
	copy(pub[:], missing.Account.Key())
	if !b.Handler.Member(pub) {
		return true
	}
	if b.forged(missing) {
		slog.Warn("delivery: a letter under a member's name dropped", "reason", "forged-device", "member", hex.EncodeToString(pub[:4]))
		return true
	}
	// by the account, whatever hash is named: a forged letter takes no place among the waits of others
	node := missing.Account.ID()
	w := b.waits[node]
	if w == nil {
		if len(b.waits) >= maxListWaits {
			return false
		}
		if b.waits == nil {
			b.waits = map[[32]byte]*listWait{}
		}
		w = &listWait{pub: pub, hash: missing.Hash, since: b.Now()}
		b.waits[node] = w
		if b.Wake != nil {
			b.Wake()
		}
	}
	if at, ok := mailbox.StoredAt(ctx, envelope); ok && at.After(w.wrote) {
		w.wrote = at
	}
	for _, l := range w.letters {
		if string(l.envelope) == string(envelope) {
			return false
		}
	}
	device := string(missing.Device)
	if !b.mayHold(w, device) {
		if !w.refused {
			w.refused = true
			slog.Warn("delivery: a letter of a member left with its anchor", "reason", "need-devices-list", "member", hex.EncodeToString(pub[:4]))
		}
		return false
	}
	w.letters = append(w.letters, waitingLetter{append([]byte(nil), envelope...), device, string(missing.Hash), context.WithoutCancel(ctx)})
	return false
}

// gotList keeps the list a letter carried whole and takes the letters that waited for it.
func (b *MemberInbox) gotList(node [32]byte, list []byte) {
	sum := sha256.Sum256(list)
	key := []byte(memberListKey + listID(node, sum[:]))
	had, _ := b.Seen.Has(key)
	if err := b.Seen.PutTTL(key, list, memberListFor); err != nil {
		return
	}
	// a list that is new here starts the count of requests anew; one held already does not, or a forged
	// letter that lies on the anchor would have the sender asked without end
	if !had {
		_ = b.Seen.Delete(askKey(node))
	}
	b.keepLast(list)
	w := b.waits[node]
	if w == nil {
		return
	}
	delete(b.waits, node)
	for _, l := range w.letters {
		if l.hash == string(sum[:]) {
			b.takeLocked(l.ctx, l.envelope) // one that cannot be taken now stays with its anchor and comes again
		}
	}
}

// reply is the letter about lists that waits to go to the account.
func (b *MemberInbox) reply(node, pub [32]byte) *ListMail {
	r := b.replies[node]
	if r == nil {
		if b.replies == nil {
			b.replies = map[[32]byte]*ListMail{}
		}
		r = &ListMail{Pub: pub}
		b.replies[node] = r
		if b.Wake != nil {
			b.Wake()
		}
	}
	return r
}

// askedFor notes a request for our list from the account: it has not got the list, so letters carry it again.
func (b *MemberInbox) askedFor(node, pub [32]byte) {
	_ = b.Seen.Delete(hasKey(node))
	now := b.Now()
	if at, ok := b.answered[node]; ok && now.Sub(at) < listAnswerEvery {
		return
	}
	if b.answered == nil {
		b.answered = map[[32]byte]time.Time{}
	}
	for n, at := range b.answered {
		if now.Sub(at) >= listAnswerEvery {
			delete(b.answered, n)
		}
	}
	b.answered[node] = now
	b.reply(node, pub).Answer = true
}

// confirm tells the account that its list of seq is held.
func (b *MemberInbox) confirm(node, pub [32]byte, seq uint64) {
	now := b.Now()
	if c, ok := b.confirmed[node]; ok && c.seq == seq && now.Sub(c.at) < listConfirmEvery {
		return
	}
	if b.confirmed == nil {
		b.confirmed = map[[32]byte]sentConfirm{}
	}
	for n, c := range b.confirmed {
		if now.Sub(c.at) >= listConfirmEvery {
			delete(b.confirmed, n)
		}
	}
	b.confirmed[node] = sentConfirm{seq, now}
	b.reply(node, pub).Has = seq
}

func hasKey(node [32]byte) []byte { return []byte(memberHasKey + hex.EncodeToString(node[:])) }

// holds notes that the account has our list of seq.
func (b *MemberInbox) holds(node [32]byte, seq uint64) {
	_ = b.Seen.PutTTL(hasKey(node), binary.BigEndian.AppendUint64(nil, seq), memberHasFor)
}

// unconfirmed says, for the seq of our list, whether a letter to the account has to carry it.
func (b *MemberInbox) unconfirmed(node [32]byte) func(seq uint64) bool {
	return func(seq uint64) bool {
		had, err := b.Seen.Get(hasKey(node))
		return err != nil || len(had) != 8 || binary.BigEndian.Uint64(had) != seq
	}
}

func askKey(node [32]byte) []byte { return []byte(memberAskKey + hex.EncodeToString(node[:])) }

// mayAsk says whether the sender is to be asked for its list now, and counts the request: by the sender, whatever
// hash its letters name. The count is kept in the store: a node that restarts does not start over.
func (b *MemberInbox) mayAsk(node [32]byte, wrote, now time.Time) bool {
	k := askKey(node)
	var first, last time.Time
	var n byte
	if v, err := b.Seen.Get(k); err == nil && len(v) == 17 {
		first = time.Unix(0, int64(binary.BigEndian.Uint64(v)))
		last, n = time.Unix(0, int64(binary.BigEndian.Uint64(v[8:]))), v[16]
	}
	switch {
	case n == 0 || now.Sub(first) >= listAskDay:
		first, n = now, 0
	case n >= listAsks:
		return false
	case now.Sub(last) < listAskGap || !wrote.After(last) && now.Sub(last) < listAskEvery:
		return false
	}
	v := binary.BigEndian.AppendUint64(nil, uint64(first.UnixNano()))
	v = append(binary.BigEndian.AppendUint64(v, uint64(now.UnixNano())), n+1)
	return b.Seen.PutTTL(k, v, listAskDay) == nil
}

// Due returns the letters about device lists that are to be sent now, and stops waiting here for the lists
// that did not come: their letters stay with the anchor and are offered again.
func (b *MemberInbox) Due(now time.Time) []ListMail {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []ListMail
	for _, r := range b.replies {
		out = append(out, *r)
	}
	b.replies = nil
	for key, w := range b.waits {
		if now.Sub(w.since) >= listHold {
			delete(b.waits, key)
			if w.asked && len(w.letters) > 0 {
				slog.Warn("delivery: letters of a member not taken", "reason", "need-devices-list", "member", hex.EncodeToString(w.pub[:4]), "letters", len(w.letters))
			}
			continue
		}
		if b.mayAsk(keys.New(keys.Ed25519, w.pub[:]).ID(), w.wrote, now) {
			w.asked = true
			out = append(out, ListMail{Pub: w.pub, Want: w.hash})
		}
	}
	return out
}

// sendListMail sends what is due about device lists.
func (s *Service) sendListMail(ctx context.Context) {
	side := s.members.Load()
	if side == nil {
		return
	}
	due := side.inbox.Due(s.cfg.Now())
	if len(due) == 0 {
		return
	}
	addresser, ok := side.inbox.Handler.(MemberAddresser)
	qm, mail := s.cfg.Mail.(QueueMail)
	if !ok || !mail {
		return
	}
	for _, d := range due {
		to, ok := addresser.MemberAddressOf(d.Pub)
		if !ok {
			continue
		}
		content, err := memberPlain(&chatpb.PersonalMessageProto{Control: &chatpb.Control{
			Kind: &chatpb.Control_Devices{Devices: &chatpb.DevicesAsk{Want: d.Want, Has: d.Has}}}})
		if err != nil {
			continue
		}
		// a request and an answer carry the list; a confirmation follows the rule of any letter
		whole := side.inbox.unconfirmed(to.Node)
		if len(d.Want) > 0 || d.Answer {
			whole = func(uint64) bool { return true }
		}
		env, err := sealMember(side.self, to, content, s.cfg.Now(), whole)
		if err != nil {
			continue
		}
		for _, t := range live(to.Queues, s.cfg.Now()) {
			if qm.DepositTo(ctx, t, env) == nil {
				break
			}
		}
	}
}
