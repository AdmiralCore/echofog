package links

// The short form of a link (objects.md §10.4): the full link lies on a mail anchor of its owner.

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// ReachCard names the card of the standing link of a node without a listener.
const ReachCard = "reach"

const (
	// shortenGrace is how long a link waits for its card to be put: past it the long one is shown at once.
	shortenGrace = time.Second
	// putTerm bounds the putting that goes on behind.
	putTerm = 30 * time.Second
)

var (
	// ErrNoLinkCard is an anchor that answers and has no card for the link.
	ErrNoLinkCard = node.ErrNoLinkCard
	// ErrNoCardReach reports a short link whose card could not be fetched.
	ErrNoCardReach = errors.New("links: the card of the link could not be fetched")
)

// LinkCards keeps full links on mail anchors. *node.Runtime satisfies it.
type LinkCards interface {
	// PutLinkCard puts blob on an anchor under the token of the link named name.
	PutLinkCard(ctx context.Context, name string, blob []byte) (anchor [32]byte, token [16]byte, err error)
	// GetLinkCard fetches what lies there with that sum; ErrNoLinkCard when it is gone.
	GetLinkCard(ctx context.Context, anchor [32]byte, token [16]byte, sum [8]byte) ([]byte, error)
}

// Shorten makes l the short form of itself, the long one kept in Full. It does not wait for an anchor: a
// link whose card is not there yet, or cannot be put, stays long and says ShortPending; the putting goes
// on, and a later call finds the card there.
func (s *Service) Shorten(ctx context.Context, name string, l *Link) {
	if s.cfg.LinkCards == nil {
		return
	}
	pl, err := objects.ParseLink(l.URL)
	if err != nil {
		return
	}
	card, err := objects.VerifyCard(pl.Card, s.cfg.Clock.Now())
	if err != nil || len(card.Account.Key()) != 32 {
		return
	}
	// the anchor is not told the access secret, and the entry line stays in sight
	blob, err := rebuild(pl, nil)
	if err != nil {
		return
	}
	short := objects.ShortLink{Account: [32]byte(card.Account.Key()), Secret: pl.Secret, Node: pl.Node}
	type put struct {
		anchor [32]byte
		token  [16]byte
		err    error
	}
	done := make(chan put, 1)
	pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), putTerm)
	go func() {
		defer cancel()
		anchor, token, err := s.cfg.LinkCards.PutLinkCard(pctx, name, []byte(blob))
		done <- put{anchor, token, err}
	}()
	grace := time.NewTimer(shortenGrace)
	defer grace.Stop()
	l.ShortPending = true
	select {
	case p := <-done:
		if p.err != nil {
			return
		}
		short.Anchor, short.Token = p.anchor, p.token
	case <-grace.C:
		return
	case <-ctx.Done():
		return
	}
	l.ShortPending = false
	sum := sha256.Sum256([]byte(blob))
	copy(short.Sum[:], sum[:])
	l.Full, l.FullWeb = l.URL, l.Web
	l.URL = objects.EncodeShortLink(short)
	l.Web = s.web(l.URL)
}

// rebuild writes the long link of pl again, with the secret given and without the entry line.
func rebuild(pl *objects.Link, secret []byte) (string, error) {
	if pl.Intro != nil {
		return objects.EncodeLinkIntro(pl.Card, secret, pl.Epoch, pl.Intro)
	}
	return objects.EncodeLinkEpoch(pl.Card, secret, pl.Epoch)
}

// Expand is the long form of a link: a short one is fetched from its anchor and checked against the
// sum and the account of the link; any other text comes back as it is.
func (s *Service) Expand(ctx context.Context, text string) (string, error) {
	short, err := parseShort(text)
	switch {
	case errors.Is(err, objects.ErrNotShort):
		return text, nil
	case errors.Is(err, objects.ErrOtherVersion):
		return "", ErrOtherVersion
	case err != nil:
		return "", fmt.Errorf("%w: %v", ErrNotLink, err)
	case s.cfg.LinkCards == nil:
		return "", ErrNoCardReach
	}
	// before the fetch: the entry node of the link may be the only way into the network
	if short.Node != "" && s.cfg.UseEntry != nil {
		s.cfg.UseEntry(ctx, short.Node)
	}
	blob, err := s.cfg.LinkCards.GetLinkCard(ctx, short.Anchor, short.Token, short.Sum)
	switch {
	case errors.Is(err, node.ErrRelayRequired) && short.Node != "" && s.cfg.EntryNeedsConsent != nil && s.cfg.EntryNeedsConsent(short.Node):
		return "", ErrEntryNeedsConsent
	case errors.Is(err, ErrNoLinkCard):
		return "", ErrRevoked
	case err != nil:
		return "", fmt.Errorf("%w: %v", ErrNoCardReach, err)
	}
	if sum := sha256.Sum256(blob); [8]byte(sum[:8]) != short.Sum {
		return "", fmt.Errorf("%w: the card is not the one of the link", ErrMismatch)
	}
	pl, err := objects.ParseLink(string(blob))
	if err != nil {
		return "", fmt.Errorf("%w: the card of the link", ErrMismatch)
	}
	card, err := objects.VerifyCard(pl.Card, s.cfg.Clock.Now())
	switch {
	case errors.Is(err, objects.ErrExpired):
		return "", ErrExpired
	case err != nil || string(card.Account.Key()) != string(short.Account[:]):
		return "", fmt.Errorf("%w: the card is of another account", ErrMismatch)
	}
	long, err := rebuild(pl, short.Secret)
	if err != nil {
		return "", fmt.Errorf("%w: the card of the link", ErrMismatch)
	}
	return objects.WithEntryNode(long, short.Node), nil
}

func parseShort(text string) (*objects.ShortLink, error) {
	return objects.ParseShortLink(joinWrapped(strings.TrimSpace(text)))
}

// PreviewShort is what a short link says without a network: whose it is and of which kind.
func PreviewShort(text string) (*Preview, bool) {
	short, err := parseShort(text)
	if err != nil {
		return nil, false
	}
	p := &Preview{Kind: KindContact, Node: keys.New(keys.Ed25519, short.Account[:]).ID()}
	if short.Secret != nil {
		p.Kind = KindInvitation
	}
	return p, true
}
