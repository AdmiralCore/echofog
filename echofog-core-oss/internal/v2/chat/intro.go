package chat

// Introductions on the way out: who is owed ours, and what keeps the card of a peer fresh
// (services.md 4.2.1, 4.3).

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// maxTookIntro bounds the letters remembered as having come with an introduction.
const maxTookIntro = 64

func (s *Service) rememberIntro(envelope []byte) {
	h := sha256.Sum256(envelope)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.cameWithIntro) >= maxTookIntro {
		s.cameWithIntro = s.cameWithIntro[1:]
	}
	s.cameWithIntro = append(s.cameWithIntro, h)
}

// TookIntro says, once, whether this letter came with an introduction that held.
func (s *Service) TookIntro(envelope []byte) bool {
	h := sha256.Sum256(envelope)
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.Index(s.cameWithIntro, h)
	if i < 0 {
		return false
	}
	s.cameWithIntro = slices.Delete(s.cameWithIntro, i, i+1)
	return true
}

// ForgetIntro drops how node introduced itself: its queues are written to no more.
func (s *Service) ForgetIntro(node [32]byte) {
	if d, ok := s.cfg.Dir.(*KnownDir); ok {
		d.mu.Lock()
		delete(d.intros, node)
		d.mu.Unlock()
		_ = d.cfg.KV.Delete(introKey(node))
	}
}

// toldPrefix keys the version of our card an account was last sent.
const toldPrefix = "told:"

func toldKey(node [32]byte) []byte { return []byte(toldPrefix + hex.EncodeToString(node[:])) }

// marshalInner serialises the Inner of a letter to node. Our introduction goes in the letter that
// starts a session, in one asked to carry it (carry), and once in a letter to an account that
// introduced itself and does not have this version of our card yet. One that does not fit the bucket
// of such a letter waits for a shorter one.
// told is the version of the card the letter carries, nil without one: it counts as told when the
// letter is delivered.
func (s *Service) marshalInner(node [32]byte, in *chatpb.Inner, carry bool) (raw, told []byte, err error) {
	plain := func() ([]byte, []byte, error) {
		raw, err := chatpb.PadInner(in)
		return raw, nil, err
	}
	own := s.ownIntro()
	if own == nil {
		return plain()
	}
	hash := chatpb.CardHash(own.GetDevices(), own.GetAnchors())
	if len(in.PqxdhInit) == 0 && !carry {
		k, ok := s.cfg.Dir.(introKeeper)
		if !ok {
			return plain()
		}
		if _, introduced := k.Introduced(node); !introduced {
			return plain()
		}
		if had, err := s.cfg.Store.Get(toldKey(node)); err == nil && bytes.Equal(had, hash) {
			return plain()
		}
	}
	in.Intro = own
	if raw, err = objects.Marshal(in); err != nil {
		return nil, nil, err
	}
	if _, err := chatpb.ParseInner(raw); err != nil {
		in.Intro = nil
		return plain()
	}
	if raw, err = chatpb.PadInner(in); err != nil {
		return nil, nil, err
	}
	return raw, hash, nil
}

func (s *Service) ownIntro() *chatpb.Intro {
	if s.cfg.Intro == nil {
		return nil
	}
	return s.cfg.Intro()
}

// introLetter is a letter that says where to write to us and carries our introduction.
func introLetter(in *chatpb.Intro) *chatpb.PersonalMessageProto {
	return &chatpb.PersonalMessageProto{Control: &chatpb.Control{Kind: &chatpb.Control_Mailboxes{
		Mailboxes: &chatpb.MailboxQueues{Queues: []*chatpb.QueueRef{in.GetPrivate(), in.GetRecovery()}}}}}
}

// introduceAhead sends our introduction in a letter of its own before a first message too long to
// carry it.
func (s *Service) introduceAhead(to [32]byte, size int) error {
	if size <= chatpb.MaxIntroBucket {
		return nil
	}
	s.mu.Lock()
	_, talked := s.talked[to]
	s.mu.Unlock()
	own := s.ownIntro()
	if talked || own == nil {
		return nil
	}
	_, err := s.put(to, introLetter(own), false, false, false)
	return err
}

// confirmed says whether a letter that was taken is answered with a receipt: the letter of a person,
// and the one that only introduces its sender (it lies in a mailbox until it is confirmed).
func confirmed(pm *chatpb.PersonalMessageProto) bool {
	c := pm.GetControl()
	return c == nil || c.GetMailboxes() != nil
}

// answerAddressRequest sends node our introduction again: it asked for our address. One answer is
// on its way at a time, however often it asks.
func (s *Service) answerAddressRequest(node [32]byte) {
	own := s.ownIntro()
	if own == nil {
		return
	}
	s.mu.Lock()
	for _, it := range s.items {
		if it.To == node && it.Carry && it.active() {
			s.mu.Unlock()
			return
		}
	}
	s.mu.Unlock()
	_ = s.cfg.Store.Delete(toldKey(node))
	_, _ = s.put(node, introLetter(own), false, false, false)
}

// noteCard asks node for its address again when a letter names another version of its card than the
// one we keep (at most once in askEvery and askPerDay a day, through its recovery queue).
func (s *Service) noteCard(ctx context.Context, node [32]byte, hash []byte) {
	k, ok := s.cfg.Dir.(introKeeper)
	if len(hash) != chatpb.CardHashLen || !ok {
		return
	}
	got, introduced := k.Introduced(node)
	if !introduced || bytes.Equal(got.Hash, hash) {
		return
	}
	_, book, ok := s.queues()
	if !ok {
		return
	}
	if all := book.Addresses(node); len(live(all.Recovery, s.cfg.Now())) > 0 {
		s.recover(ctx, all, node, false) // a letter that names the card is no reason to hurry
	}
}

// wakeEvery is the least between two wakings of an account's letters by a new address of it.
const wakeEvery = 10 * time.Second

// addressNow marks the mailbox addresses known of node.
func (s *Service) addressNow(node [32]byte) []byte {
	_, book, ok := s.queues()
	if !ok {
		return nil
	}
	all := book.Addresses(node)
	return append(addressMark(all.Private), addressMark(all.Recovery)...)
}

// addressCame sends at once what waits for node: it has a new address.
func (s *Service) addressCame(node [32]byte) {
	now := s.cfg.Now()
	s.mu.Lock()
	if at, ok := s.woke[node]; ok && now.Sub(at) < wakeEvery {
		s.mu.Unlock()
		return
	}
	if s.woke == nil || len(s.woke) >= 4096 {
		s.woke = map[[32]byte]time.Time{}
	}
	s.woke[node] = now
	s.mu.Unlock()
	s.RetryNow(&node)
}
