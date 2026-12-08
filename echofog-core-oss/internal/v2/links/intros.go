package links

// The parameter i of a link (objects.md §10.1): a link that can be written to while its node is away.

import (
	"errors"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/access"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

const (
	// ContactQueue names the queue of the contact link of the node.
	ContactQueue = "contact"
	// contactQueueLife is how long the queue of a contact link lasts.
	contactQueueLife = 14 * 24 * time.Hour
)

// PassQueue names the queue of the link of an invitation.
func PassQueue(id access.PassID) string { return node.PersonalLinkPrefix + id.String() }

// Intros is the account card behind the links. *node.Runtime satisfies it.
type Intros interface {
	// LinkIntro is the parameter i over a queue of its own, named name, that ends at until.
	LinkIntro(name string, until time.Time, public bool) ([]byte, error)
	// CloseLinkQueue ends that queue.
	CloseLinkQueue(name string) error
	// OfferLink takes the intro of a link this node opens: account is the node of its card.
	OfferLink(account [32]byte, in *chatpb.LinkIntro) error
}

// ErrNoIntro is a link that cannot be written to without a session.
var ErrNoIntro = errors.New("links: the link carries no intro")

// withIntro is url, the link of card, with the parameter i; url itself when there is no card to give
// yet or the link would not hold it.
func (s *Service) withIntro(url string, card, secret []byte, name string, until time.Time, public bool) string {
	if s.cfg.Intros == nil {
		return url
	}
	intro, err := s.cfg.Intros.LinkIntro(name, until, public)
	if err != nil {
		return url
	}
	long, err := objects.EncodeLinkIntro(card, secret, nil, intro)
	if err != nil {
		return url
	}
	return long
}

// Introduce takes the intro of a link into the chat directory: the node of the link can then be
// written to although it does not answer. ErrNoIntro when the link has none.
func (s *Service) Introduce(link string) error {
	pv, err := s.Open(link)
	if err != nil {
		return err
	}
	if pv.Intro == nil || s.cfg.Intros == nil {
		return ErrNoIntro
	}
	return s.cfg.Intros.OfferLink(pv.Node, proto.CloneOf(pv.Intro))
}

// Revoke ends the queue of the link of an invitation that was revoked or used up.
func (s *Service) Revoke(id access.PassID) error {
	if s.cfg.Intros == nil {
		return nil
	}
	return s.cfg.Intros.CloseLinkQueue(PassQueue(id))
}
