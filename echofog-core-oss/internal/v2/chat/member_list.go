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
)

// The device lists of the members (services.md 4.2.2): a sender puts its list into every letter to a member
// until that member says it holds the list of that seq, and names it by hash afterwards. A receiver that has
// not got a named list leaves the letter with its anchor and asks. The request and the answer carry their
// sender's list whole, so neither waits for anything.
const (
	memberListKey = "mllist:"
	// memberListFor is how long a list is kept: no longer than a devices/2 object is valid.
	memberListFor = 30 * 24 * time.Hour
	memberHasKey  = "mlhas:"
	// memberHasFor is how long a confirmation counts: well inside memberListFor, so that the list is sent
	// again before the member drops it.
	memberHasFor = 7 * 24 * time.Hour
	// listConfirmEvery is the least time between two confirmations of one seq to one account.
	listConfirmEvery = 10 * time.Minute
	// listAskAgain is the pause after a list was asked for in vain.
	listAskAgain = time.Hour
	// A letter waits here for its list for listHold; the list is asked for listAsks times, listAskEvery apart.
	listHold     = 2 * time.Minute
	listAskEvery = 40 * time.Second
	listAsks     = 3
	// listAnswerEvery is the least time between two answers to one account.
	listAnswerEvery = 20 * time.Second
	// What waits is bounded; a letter over it stays with its anchor and comes again.
	maxListWaits   = 64
	maxListLetters = 16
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
	envelope []byte
	ctx      context.Context
}

type listWait struct {
	pub          [32]byte
	hash         []byte
	since, asked time.Time
	asks         int
	letters      []waitingLetter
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

// await keeps a letter whose list is unknown. false: it never will be taken.
func (b *MemberInbox) await(ctx context.Context, envelope []byte, missing *chatpb.MissingList) (ack bool) {
	var pub [32]byte
	copy(pub[:], missing.Account.Key())
	if !b.Handler.Member(pub) {
		return true
	}
	key := listID(missing.Account.ID(), missing.Hash)
	w := b.waits[key]
	if w == nil {
		if at, ok := b.gaveUp[key]; ok && b.Now().Sub(at) < listAskAgain {
			return false
		}
		if len(b.waits) >= maxListWaits {
			return false
		}
		if b.waits == nil {
			b.waits = map[string]*listWait{}
		}
		w = &listWait{pub: pub, hash: missing.Hash, since: b.Now()}
		b.waits[key] = w
		if b.Wake != nil {
			b.Wake()
		}
	}
	for _, l := range w.letters {
		if string(l.envelope) == string(envelope) {
			return false
		}
	}
	if len(w.letters) < maxListLetters {
		w.letters = append(w.letters, waitingLetter{append([]byte(nil), envelope...), context.WithoutCancel(ctx)})
	}
	return false
}

// gotList keeps the list a letter carried whole and takes the letters that waited for it.
func (b *MemberInbox) gotList(node [32]byte, list []byte) {
	sum := sha256.Sum256(list)
	key := listID(node, sum[:])
	if err := b.Seen.PutTTL([]byte(memberListKey+key), list, memberListFor); err != nil {
		return
	}
	delete(b.gaveUp, key)
	w := b.waits[key]
	if w == nil {
		return
	}
	delete(b.waits, key)
	for _, l := range w.letters {
		b.takeLocked(l.ctx, l.envelope) // one that cannot be taken now stays with its anchor and comes again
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
	for key, at := range b.gaveUp {
		if now.Sub(at) >= listAskAgain {
			delete(b.gaveUp, key)
		}
	}
	for key, w := range b.waits {
		switch {
		case now.Sub(w.since) >= listHold:
			delete(b.waits, key)
			if b.gaveUp == nil {
				b.gaveUp = map[string]time.Time{}
			}
			b.gaveUp[key] = now
			slog.Warn("delivery: letters of a member not taken", "reason", "need-devices-list", "member", hex.EncodeToString(w.pub[:4]), "letters", len(w.letters), "asked", w.asks)
		case w.asks < listAsks && (w.asks == 0 || now.Sub(w.asked) >= listAskEvery):
			w.asks, w.asked = w.asks+1, now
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
