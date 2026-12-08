package app

// The space invitation of a maker without a listener: echofog-group:3 (docs/protocol/v2/group-invite.md
// section 1.3). It carries, besides what :2 does, the way to the maker (c: its invitation card and
// the secret of it) and, if the maker chose, keys of others who may let a newcomer in (d).

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

const (
	linkPrefix3 = "echofog-group:3:"
	// maxDeciders bounds d; maxInviteCard the card of c, as a reach record bounds it.
	maxDeciders   = 4
	maxInviteCard = 1024
	// linkCardUses is how many may enter the maker by one link whose uses have no limit.
	linkCardUses = 1000
	// linkCardPrefix keeps the way of each of our links, so that the same link is shown again.
	linkCardPrefix = "lc/"
)

// ErrInviteTooLong: the link does not fit its limit.
var ErrInviteTooLong = errors.New("app: the invitation link does not fit")

// inviteWay is c of a :3 link: an invitation card of the maker's device without an address, and the
// 16-byte access secret of it. The secret is a credential: never log it.
type inviteWay struct {
	Card []byte `json:"card"`
	S    []byte `json:"s"`
}

// digest3 is what the maker signs for a :3 link: everything :2 signs, then d and c.
func (p *invitePayload) digest3() []byte {
	b := append([]byte("echofog/v2/group-invite3\x00"), p.digest()[len("echofog/v2/group-invite\x00"):]...)
	b = append(b, byte(len(p.D)))
	for _, d := range p.D {
		b = append(b, d...)
	}
	if p.C == nil {
		b = append(b, 0)
	} else {
		b = append(b, 1)
		b = binary.BigEndian.AppendUint32(b, uint32(len(p.C.Card)))
		b = append(b, p.C.Card...)
		b = append(b, p.C.S...)
	}
	if len(p.Q) == 0 {
		return b
	}
	b = append(b, byte(len(p.Q)))
	for _, q := range p.Q {
		anchor, token, sum, _ := q.parts() // checked before the signature is
		b = append(b, q.K...)
		b = append(b, anchor[:]...)
		b = append(b, token[:]...)
		b = append(b, sum[:]...)
	}
	return b
}

// encodeInvite signs and encodes a link. With a way, deciders or admission queues it is a :3 link.
// When it does not fit, the second queue goes first, then d, then the other queue; a link that still
// does not fit is refused.
func (b *GroupBook) encodeInvite(p *invitePayload) (string, error) {
	for {
		prefix, digest := linkPrefix, p.digest()
		if p.C != nil || len(p.D) > 0 || len(p.Q) > 0 {
			prefix, digest = linkPrefix3, p.digest3()
		}
		sig, err := b.cfg.Sign(digest)
		if err != nil {
			return "", err
		}
		p.Sig = sig
		raw, err := json.Marshal(p)
		if err != nil {
			return "", err
		}
		link := prefix + base64.RawURLEncoding.EncodeToString(raw)
		switch {
		case len(link) <= maxInviteLink:
			return link, nil
		case len(p.Q) > 1:
			p.Q = p.Q[:1]
		case len(p.D) > 0:
			p.D = nil
		case len(p.Q) > 0:
			p.Q = nil
		default:
			return "", ErrInviteTooLong
		}
	}
}

// withoutWay is a link of this node signed again as :2, without c, d and q.
func (b *GroupBook) withoutWay(link string) (string, error) {
	p, err := b.parseInvite(link)
	if err != nil {
		return "", err
	}
	if p.C == nil && len(p.D) == 0 && len(p.Q) == 0 {
		return link, nil
	}
	if p.Issuer != hex.EncodeToString(b.cfg.Pub[:]) {
		return "", ErrInvite
	}
	p.C, p.D, p.Q = nil, nil, nil
	return b.encodeInvite(p)
}

// checkInvite3 checks the d, c and q of a :3 link; the card's lifetime is for who uses it.
func checkInvite3(p *invitePayload, issuer [32]byte) bool {
	if len(p.D) > maxDeciders || len(p.Q) > maxInviteQueues || (p.C == nil && len(p.D) == 0 && len(p.Q) == 0) {
		return false
	}
	for _, q := range p.Q {
		if _, ok := keyOfHex(q.K); !ok {
			return false
		}
		if _, _, _, ok := q.parts(); !ok {
			return false
		}
	}
	for _, d := range p.D {
		if _, ok := keyOfHex(d); !ok {
			return false
		}
	}
	return p.C == nil || len(p.C.Card) > 0 && len(p.C.Card) <= maxInviteCard && len(p.C.S) == 16
}

// verifyInvite checks the signature of a link of either form.
func verifyInvite(prefix string, p *invitePayload, key [32]byte) bool {
	if prefix == linkPrefix {
		p.D, p.C, p.Q = nil, nil, nil // :2 signs none of them: they are not taken from it
		return ed25519.Verify(key[:], p.digest(), p.Sig)
	}
	return checkInvite3(p, key) && ed25519.Verify(key[:], p.digest3(), p.Sig)
}

// invitePrefix is the form of a link, "" for neither.
func invitePrefix(link string) string {
	for _, p := range []string{linkPrefix, linkPrefix3} {
		if strings.HasPrefix(link, p) {
			return p
		}
	}
	return ""
}

// linkRuntime is the part of *node.Runtime behind the :3 links; a runtime without it writes :2.
type linkRuntime interface {
	ReachOnly() bool
	LinkWay(ctx context.Context, uses uint32, ttl time.Duration) (card, secret []byte, err error)
	// AddLinkWay verifies the card (an invitation card of the account, without an address, for the
	// pass of the secret) before it keeps the way.
	AddLinkWay(card, secret []byte, account node.NodeID) error
	RevokeLinkWay(ctx context.Context, secret []byte)
}

func (a *App) linkCardKey(group, nonce string) []byte {
	return []byte(linkCardPrefix + group + "/" + nonce)
}

// inviteWayOf is the way to this node kept for the link of one invitation, or nil: none was made, or
// this node has a listener and writes :2.
func (a *App) inviteWayOf(group, nonce string) *inviteWay {
	if !a.reachOnly() {
		return nil
	}
	v, err := a.cfg.Store.Get(a.linkCardKey(group, nonce))
	if err != nil {
		return nil
	}
	var w inviteWay
	if json.Unmarshal(v, &w) != nil || len(w.S) != 16 {
		return nil
	}
	return &w
}

// newInviteWay makes the way a new link carries. It is kept only once its invitation is written
// (keepInviteWay). Nil without an error: this node has a listener.
func (a *App) newInviteWay(ctx context.Context, uses uint32, exp int64) (*inviteWay, error) {
	rt, ok := a.cfg.Runtime.(linkRuntime)
	if !ok || !rt.ReachOnly() {
		return nil, nil
	}
	if uses == 0 || uses > linkCardUses {
		uses = linkCardUses
	}
	card, secret, err := rt.LinkWay(ctx, uses, time.Unix(exp, 0).Sub(a.cfg.Clock.Now()))
	if err != nil {
		return nil, err
	}
	return &inviteWay{Card: card, S: secret}, nil
}

func (a *App) keepInviteWay(group, nonce string, w *inviteWay) error {
	if w == nil {
		return nil
	}
	v, err := json.Marshal(w)
	if err != nil {
		return err
	}
	return a.cfg.Store.Put(a.linkCardKey(group, nonce), v)
}

// endWay revokes what a way leads through.
func (a *App) endWay(ctx context.Context, w *inviteWay) {
	if rt, ok := a.cfg.Runtime.(linkRuntime); ok && w != nil {
		rt.RevokeLinkWay(ctx, w.S)
	}
}

// reachOnly says whether this node has no listener.
func (a *App) reachOnly() bool {
	rt, ok := a.cfg.Runtime.(linkRuntime)
	return ok && rt.ReachOnly()
}

// dropInviteWay ends the way the link of a revoked invitation carried.
func (a *App) dropInviteWay(ctx context.Context, group, nonce string) {
	w := a.inviteWayOf(group, nonce)
	if w == nil {
		return
	}
	a.endWay(ctx, w)
	_ = a.cfg.Store.Delete(a.linkCardKey(group, nonce))
}

// useInviteWay learns the way to the maker that a :3 link carries, before the join message goes.
func (a *App) useInviteWay(p *invitePayload) error {
	if p.C == nil {
		return nil
	}
	issuer, ok := keyOfHex(p.Issuer)
	rt, has := a.cfg.Runtime.(linkRuntime)
	if !ok {
		return ErrInviteBroken
	}
	if !has {
		return nil
	}
	if err := rt.AddLinkWay(p.C.Card, p.C.S, node.NodeID(convsync.NodeOf(issuer))); err != nil {
		if errors.Is(err, objects.ErrExpired) || errors.Is(err, objects.ErrLifetime) {
			return fmt.Errorf("%w: %v", ErrInviteClock, err) // the card's term against this clock
		}
		return fmt.Errorf("%w: %v", ErrInviteWay, err)
	}
	return nil
}
