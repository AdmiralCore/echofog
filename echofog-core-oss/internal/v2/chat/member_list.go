package chat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/keys"
)

// The device lists of the members (services.md 4.2.2): a letter names its sender's list by hash, and a
// receiver that has not got it keeps the letter unacknowledged and asks. The request and the answer carry
// their sender's list whole, so neither waits for anything.
const (
	memberListKey = "mllist:"
	// memberListFor is how long a list is kept: no longer than a devices/2 object is valid.
	memberListFor = 30 * 24 * time.Hour
	// A letter waits for its list for listHold; the list is asked for listAsks times, listAskEvery apart.
	listHold     = 2 * time.Minute
	listAskEvery = 40 * time.Second
	listAsks     = 3
	// listAnswerEvery is the least time between two answers to one account.
	listAnswerEvery = 20 * time.Second
	// What waits is bounded; a letter over it stays with its anchor and comes again.
	maxListWaits   = 64
	maxListLetters = 16
)

// ListMail is a letter about a device list that is due: a request for the list with the hash Want, or, with
// no Want, the answer to one.
type ListMail struct {
	Pub  [32]byte
	Want []byte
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
	w := b.waits[key]
	if w == nil {
		return
	}
	delete(b.waits, key)
	for _, l := range w.letters {
		b.takeLocked(l.ctx, l.envelope) // one that cannot be taken now stays with its anchor and comes again
	}
}

// askedFor notes a request for our list from the account pub.
func (b *MemberInbox) askedFor(node, pub [32]byte) {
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
	b.answers = append(b.answers, ListMail{Pub: pub})
	if b.Wake != nil {
		b.Wake()
	}
}

// Due returns the letters about device lists that are to be sent now, and gives up the letters that have
// waited too long.
func (b *MemberInbox) Due(now time.Time) []ListMail {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.answers
	b.answers = nil
	for key, w := range b.waits {
		switch {
		case now.Sub(w.since) >= listHold:
			delete(b.waits, key)
			for _, l := range w.letters {
				b.refuse(l.envelope)
			}
			slog.Warn("delivery: letters of a member refused", "reason", "its device list did not come", "member", hex.EncodeToString(w.pub[:4]), "letters", len(w.letters), "asked", w.asks)
		case w.asks < listAsks && (w.asks == 0 || now.Sub(w.asked) >= listAskEvery):
			w.asks, w.asked = w.asks+1, now
			out = append(out, ListMail{Pub: w.pub, Want: w.hash})
		}
	}
	return out
}

// refuse remembers the box of a letter as done with, so that it is acknowledged when it comes again.
func (b *MemberInbox) refuse(envelope []byte) {
	if m, err := chatpb.ParseSealedEnvelope(envelope); err == nil {
		sum := sha256.Sum256(m.GetBox())
		_ = b.Seen.PutTTL([]byte(memberSeen+hex.EncodeToString(sum[:])), []byte{1}, memberSeenFor)
	}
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
			Kind: &chatpb.Control_Devices{Devices: &chatpb.DevicesAsk{Want: d.Want}}}})
		if err != nil {
			continue
		}
		env, err := SealMemberWithList(side.self, to, content, s.cfg.Now())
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
