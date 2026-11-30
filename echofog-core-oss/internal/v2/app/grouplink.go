package app

// The space invitation of a maker without a listener: echofog-group:3 (docs/protocol/v2/group-invite.md
// section 1.3). It carries, besides what :2 does, the way to the maker (c: its invitation card and
// the secret of it) and, if the maker chose, keys of others who may let a newcomer in (d).

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/internal/v2/handshake"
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
		return append(b, 0)
	}
	b = append(b, 1)
	b = binary.BigEndian.AppendUint32(b, uint32(len(p.C.Card)))
	b = append(b, p.C.Card...)
	return append(b, p.C.S...)
}

// encodeInvite signs and encodes a link. With way or deciders it is a :3 link. When it does not fit
// d goes first; a link that still does not fit is refused.
func (b *GroupBook) encodeInvite(p *invitePayload) (string, error) {
	for {
		prefix, digest := linkPrefix, p.digest()
		if p.C != nil || len(p.D) > 0 {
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
		case len(p.D) > 0:
			p.D = nil
		default:
			return "", ErrInviteTooLong
		}
	}
}

// checkInvite3 checks the d and c of a :3 link; the card's lifetime is for who uses it.
func checkInvite3(p *invitePayload, issuer [32]byte) bool {
	if len(p.D) > maxDeciders || (p.C == nil && len(p.D) == 0) {
		return false
	}
	for _, d := range p.D {
		if _, ok := keyOfHex(d); !ok {
			return false
		}
	}
	return p.C == nil || len(p.C.Card) > 0 && len(p.C.Card) <= maxInviteCard && len(p.C.S) == 16
}

// wayOfInvite verifies c of a link: an invitation card of the maker's device without an address,
// for the pass of its secret.
func wayOfInvite(p *invitePayload, now time.Time) (*objects.Card, bool) {
	issuer, ok := keyOfHex(p.Issuer)
	if !ok || p.C == nil {
		return nil, false
	}
	card, err := objects.VerifyCard(p.C.Card, now)
	if err != nil || card.Scope != objects.ScopeInvite || len(card.Body.GetAddrs()) != 0 ||
		card.NodeID != convsync.NodeOf(issuer) || !bytes.Equal(card.Body.GetInviteId(), handshake.PassID(p.C.S)) {
		return nil, false
	}
	return card, true
}

// verifyInvite checks the signature of a link of either form.
func verifyInvite(prefix string, p *invitePayload, key [32]byte) bool {
	if prefix == linkPrefix {
		p.D, p.C = nil, nil // :2 signs neither: they are not taken from it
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
	AddLinkWay(card, secret []byte, notAfter time.Time, account node.NodeID) error
	RevokeLinkWay(ctx context.Context, secret []byte)
}

func (a *App) linkCardKey(group, nonce string) []byte {
	return []byte(linkCardPrefix + group + "/" + nonce)
}

// inviteWayOf is the way to this node that the link of one invitation carries: the one kept for it,
// or a new one. Nil without an error: this node has a listener and writes :2.
func (a *App) inviteWayOf(ctx context.Context, group, nonce string, uses uint32, exp int64, make bool) (*inviteWay, error) {
	rt, ok := a.cfg.Runtime.(linkRuntime)
	if !ok || !rt.ReachOnly() {
		return nil, nil
	}
	if v, err := a.cfg.Store.Get(a.linkCardKey(group, nonce)); err == nil {
		var w inviteWay
		if json.Unmarshal(v, &w) == nil && len(w.S) == 16 {
			return &w, nil
		}
	}
	if !make {
		return nil, nil
	}
	if uses == 0 || uses > linkCardUses {
		uses = linkCardUses
	}
	card, secret, err := rt.LinkWay(ctx, uses, time.Unix(exp, 0).Sub(a.cfg.Clock.Now()))
	if err != nil {
		return nil, err
	}
	w := &inviteWay{Card: card, S: secret}
	v, err := json.Marshal(w)
	if err != nil {
		return nil, err
	}
	if err := a.cfg.Store.Put(a.linkCardKey(group, nonce), v); err != nil {
		return nil, err
	}
	return w, nil
}

// reachOnly says whether this node has no listener.
func (a *App) reachOnly() bool {
	rt, ok := a.cfg.Runtime.(linkRuntime)
	return ok && rt.ReachOnly()
}

// dropInviteWay ends the way the link of a revoked invitation carried.
func (a *App) dropInviteWay(ctx context.Context, group, nonce string) {
	w, err := a.inviteWayOf(ctx, group, nonce, 0, 0, false)
	if err != nil || w == nil {
		return
	}
	if rt, ok := a.cfg.Runtime.(linkRuntime); ok {
		rt.RevokeLinkWay(ctx, w.S)
	}
	_ = a.cfg.Store.Delete(a.linkCardKey(group, nonce))
}

// useInviteWay learns the way to the maker that a :3 link carries, before the join message goes.
func (a *App) useInviteWay(p *invitePayload) error {
	if p.C == nil {
		return nil
	}
	card, ok := wayOfInvite(p, a.cfg.Clock.Now())
	if !ok {
		return ErrInvite
	}
	rt, ok := a.cfg.Runtime.(linkRuntime)
	if !ok {
		return nil
	}
	return rt.AddLinkWay(p.C.Card, p.C.S, time.Unix(int64(card.Env.NotAfter), 0), node.NodeID(card.NodeID))
}
