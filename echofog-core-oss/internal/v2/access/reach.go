package access

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// The manager of a node without a listener (drafts/reach-card.md §2-§5): its invitation cards carry no
// address and no masking key, because the only way to the node is a circuit through its entry node.
// It has no masking keys at all, so nothing is rotated when a pass is revoked: the node refuses the
// circuit of a revoked pass itself (§5).

// Limits of a node without a listener (drafts/reach-card.md §3, §4).
const (
	// StandingEntries is the size of the standing contact invitation. It does not bound how many come
	// by it over its life: its count of entries stops one short.
	StandingEntries = 64
	// StandingRenewBefore: a new standing invitation is made when the current one has less left.
	StandingRenewBefore = 7 * 24 * time.Hour
	// MaxPendingContacts is how many redeemers the user has not accepted may hold a pass at once.
	MaxPendingContacts = 100
	// MaxNewPendingPerHour bounds the new passes of such redeemers.
	MaxNewPendingPerHour = 30
	// PendingTTL is how long such a pass lives unless the redeemer is accepted.
	PendingTTL = 7 * 24 * time.Hour
)

// NoListener reports a manager of a node without a listener.
func (m *Manager) NoListener() bool { return m != nil && m.noListener }

// Barred reports an account the user blocked. It must be called without m.mu.
func (m *Manager) Barred(node [32]byte) bool { return m != nil && m.barred != nil && m.barred(node) }

// isAccepted asks the application about a contact. It must be called without m.mu.
func (m *Manager) isAccepted(node [32]byte) bool { return m.accepted == nil || m.accepted(node) }

// issueAddresslessCardLocked builds, signs and checks the invitation card of a node without a listener.
func (m *Manager) issueAddresslessCardLocked(ctx context.Context, pid PassID, now time.Time) (*cards.IssuedCard, *objects.Card, error) {
	ic, err := m.cards.IssueInvite(ctx, cards.InviteOptions{InviteID: pid.Bytes(), OnlyThese: true, Addressless: true})
	if err != nil {
		return nil, nil, fmt.Errorf("%w: invitation card: %v", ErrState, err)
	}
	c, err := objects.VerifyCard(ic.Envelope, now)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: invitation card: %v", ErrState, err)
	}
	if c.Scope != objects.ScopeInvite || !bytesEqual(c.Body.GetInviteId(), pid[:]) ||
		len(c.Body.GetAddrs()) != 0 || len(c.Body.GetMaskKeys()) != 0 {
		return nil, nil, fmt.Errorf("%w: an invitation card without a listener carries an address, a key or another pass", ErrState)
	}
	return ic, c, nil
}

// mintAddresslessLocked is Mint on a node without a listener.
func (m *Manager) mintAddresslessLocked(ctx context.Context, linkTTL, accessTTL time.Duration, maxEntries uint32,
	standing bool) (*invitationRecord, error) {
	if len(m.invitations) >= MaxPasses {
		return nil, ErrLimit
	}
	now := m.clk.Now()
	secret, pid, err := m.newPassIDLocked()
	if err != nil {
		return nil, err
	}
	ic, card, err := m.issueAddresslessCardLocked(ctx, pid, now)
	if err != nil {
		wipe(secret)
		return nil, err
	}
	expires := minInt64(unix(now.Add(linkTTL)), int64(card.Env.NotAfter))
	rec := &invitationRecord{
		PassID: pid, Secret: secret, Created: unix(now), LinkExpires: expires,
		AccessSecs: int64(accessTTL / time.Second), CardNotAfter: int64(card.Env.NotAfter),
		MaxEntries: maxEntries, Card: append([]byte(nil), ic.Envelope...), Standing: standing,
	}
	if err := m.saveInvitation(rec); err != nil {
		wipe(secret)
		return nil, fmt.Errorf("%w: save invitation: %v", ErrState, err)
	}
	m.invitations[pid] = rec
	return rec, nil
}

// StandingInvite returns the standing contact invitation of a node without a listener, making one
// when there is none that stays valid for StandingRenewBefore (drafts/reach-card.md §3). The old one
// stays valid to its own end. Asking again returns the same link.
func (m *Manager) StandingInvite(ctx context.Context) (Info, error) {
	return m.standingInvite(ctx, false)
}

// NameInvite is the invitation published under the user name: made and renewed as the standing one,
// and apart from it, so that either can be revoked alone (names.md §3).
func (m *Manager) NameInvite(ctx context.Context) (Info, error) { return m.standingInvite(ctx, true) }

func (m *Manager) standingInvite(ctx context.Context, name bool) (Info, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return Info{}, ErrClosed
	}
	if !m.noListener {
		return Info{}, fmt.Errorf("%w: a node with a listener has no standing invitation", ErrConfig)
	}
	now := m.clk.Now()
	var best *invitationRecord
	for _, r := range m.invitations {
		if !r.Standing || r.Name != name || !invitationActive(r, now) || r.LinkExpires-unix(now) < int64(StandingRenewBefore/time.Second) {
			continue
		}
		if best == nil || r.LinkExpires > best.LinkExpires {
			best = r
		}
	}
	if best == nil {
		var err error
		if best, err = m.mintAddresslessLocked(ctx, m.linkTTL, m.accessTTL, StandingEntries, true); err != nil {
			return Info{}, err
		}
		if name {
			next := *best
			next.Name = true
			if err := m.saveInvitation(&next); err != nil {
				return Info{}, fmt.Errorf("%w: save invitation: %v", ErrState, err)
			}
			*best = next
		}
	}
	return m.infoInvitationLocked(best, now), nil
}

// RevokeStanding revokes every standing contact invitation. Contacts keep their personal passes.
func (m *Manager) RevokeStanding(ctx context.Context) error { return m.revokeStanding(false) }

// RevokeNameInvites revokes every invitation made by NameInvite.
func (m *Manager) RevokeNameInvites(ctx context.Context) error { return m.revokeStanding(true) }

func (m *Manager) revokeStanding(name bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrClosed
	}
	var list []*invitationRecord
	for _, r := range m.invitations {
		if r.Standing && r.Name == name && !r.Revoked {
			list = append(list, r)
		}
	}
	return m.markRevokedLocked(list)
}

// activePersonalLocked is the active personal pass of a contact with the latest expiry, or nil.
func (m *Manager) activePersonalLocked(node [32]byte, now time.Time) *personalRecord {
	var best *personalRecord
	for _, r := range m.personal {
		if r.Node != node || !personalActive(r, now) {
			continue
		}
		if best == nil || r.Expires > best.Expires {
			best = r
		}
	}
	return best
}

// Grant returns the personal pass this node gives to a contact it opened a session with, so that the
// contact can open the next one (drafts/reach-card.md §4). byLink says the user opened the
// contact's link with this session, which accepts the contact (it is saved only after). A session
// this node opened by itself accepts nobody: an active pass is reused and stays as it is, and a
// stranger without one gets a pending pass under the limits of the pending ones. A blocked account
// gets nothing.
func (m *Manager) Grant(ctx context.Context, node, device [32]byte, byLink bool) (Info, error) {
	if node == ([32]byte{}) {
		return Info{}, fmt.Errorf("%w: no contact node id", ErrConfig)
	}
	if m.Barred(node) {
		return Info{}, ErrRevoked
	}
	accepted := byLink || m.isAccepted(node) // before the lock
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return Info{}, ErrClosed
	}
	now := m.clk.Now()
	var next personalRecord
	if r := m.activePersonalLocked(node, now); r != nil {
		next = *r
		if byLink {
			next.Pending = false
		}
		if !next.Pending {
			next.Expires = laterUnix(r.Expires, m.capped(now, m.personalTTL))
			next.LastSeen = unix(now)
		}
		next.Device = device
	} else {
		pending := m.noListener && !accepted
		if len(m.personal) >= MaxPasses || (pending && !m.pendingRoomLocked(now)) {
			return Info{}, ErrLimit
		}
		secret, pid, err := m.newPassIDLocked()
		if err != nil {
			return Info{}, err
		}
		next = personalRecord{PassID: pid, Secret: secret, Created: unix(now), Expires: m.capped(now, m.personalTTL),
			LastSeen: unix(now), CardVersion: m.contactsVersion, Node: node, Device: device}
		if pending {
			next.Pending = true
			next.Expires = m.capped(now, PendingTTL)
		}
	}
	if err := m.savePersonal(&next); err != nil {
		return Info{}, fmt.Errorf("%w: save personal pass: %v", ErrState, err)
	}
	if r := m.personal[next.PassID]; r != nil {
		*r = next
	} else {
		m.personal[next.PassID] = &next
	}
	return m.infoPersonalLocked(&next, now), nil
}

// Pass returns one pass. The Info carries the secret: never log it.
func (m *Manager) Pass(id PassID) (Info, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed {
		return Info{}, false
	}
	now := m.clk.Now()
	if r := m.personal[id]; r != nil {
		return m.infoPersonalLocked(r, now), true
	}
	if r := m.invitations[id]; r != nil {
		return m.infoInvitationLocked(r, now), true
	}
	if r := m.groups[id]; r != nil {
		return m.infoGroupLocked(r, now), true
	}
	return Info{}, false
}

// Reachable lists the passes that must be reachable through the entry node now, the most important
// first (drafts/reach-card.md §5): invitations with entries left, personal passes by last use,
// group passes, and the pending passes last. The entry node holds a bounded number of IDs, so the
// order matters.
func (m *Manager) Reachable() []Info {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed {
		return nil
	}
	now := m.clk.Now()
	var invites []*invitationRecord
	for _, r := range m.invitations {
		if invitationActive(r, now) && len(r.Secret) == secretLen {
			invites = append(invites, r)
		}
	}
	sort.Slice(invites, func(i, j int) bool {
		if invites[i].Created != invites[j].Created {
			return invites[i].Created > invites[j].Created
		}
		return bytesCompare(invites[i].PassID[:], invites[j].PassID[:]) < 0
	})
	var personal []*personalRecord
	for _, r := range m.personal {
		if personalActive(r, now) && len(r.Secret) == secretLen {
			personal = append(personal, r)
		}
	}
	sort.Slice(personal, func(i, j int) bool {
		a, b := personal[i], personal[j]
		if a.Pending != b.Pending {
			return !a.Pending
		}
		if a.LastSeen != b.LastSeen {
			return a.LastSeen > b.LastSeen
		}
		return bytesCompare(a.PassID[:], b.PassID[:]) < 0
	})
	out := make([]Info, 0, len(invites)+len(personal)+len(m.groups))
	for _, r := range invites {
		out = append(out, m.infoInvitationLocked(r, now))
	}
	groups := m.activeGroupsLocked(now)
	for _, r := range personal {
		if r.Pending && groups != nil {
			for _, g := range groups {
				out = append(out, m.infoGroupLocked(g, now))
			}
			groups = nil
		}
		out = append(out, m.infoPersonalLocked(r, now))
	}
	for _, g := range groups {
		out = append(out, m.infoGroupLocked(g, now))
	}
	return out
}

// Promote gives the full term to the pending passes whose contact the user has accepted since.
func (m *Manager) Promote() error {
	m.mu.RLock()
	var pending []PassID
	var nodes [][32]byte
	for id, r := range m.personal {
		if r.Pending && !r.Revoked {
			pending, nodes = append(pending, id), append(nodes, r.Node)
		}
	}
	m.mu.RUnlock()
	var accepted []PassID
	for i, id := range pending {
		if m.isAccepted(nodes[i]) {
			accepted = append(accepted, id)
		}
	}
	if len(accepted) == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrClosed
	}
	now := m.clk.Now()
	var errs []error
	for _, id := range accepted {
		r := m.personal[id]
		if r == nil || !r.Pending || !personalActive(r, now) {
			continue
		}
		next := *r
		next.Pending = false
		next.Expires = laterUnix(r.Expires, m.capped(now, m.personalTTL))
		if err := m.savePersonal(&next); err != nil {
			errs = append(errs, fmt.Errorf("%w: save personal pass: %v", ErrState, err))
			continue
		}
		*r = next
	}
	return errors.Join(errs...)
}

// pendingRoomLocked says whether one more redeemer the user has not accepted may get a pass.
func (m *Manager) pendingRoomLocked(now time.Time) bool {
	active, recent := 0, 0
	hourAgo := unix(now.Add(-time.Hour))
	for _, r := range m.personal {
		if !r.Pending || r.Newcomer {
			continue
		}
		if personalActive(r, now) {
			active++
		}
		if r.Created > hourAgo {
			recent++
		}
	}
	return active < MaxPendingContacts && recent < MaxNewPendingPerHour
}

// RevokeNewcomer ends the passes an account got by a space link and was not accepted with: it is
// removed from the space, and what let it in goes with it (T11). It tells how many ended.
func (m *Manager) RevokeNewcomer(node [32]byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return 0, ErrClosed
	}
	now := m.clk.Now()
	n := 0
	var errs []error
	for _, r := range m.personal {
		if r.Node != node || !r.Newcomer || !r.Pending || r.Revoked {
			continue
		}
		if _, err := m.revokePersonalLocked(r, now); err != nil {
			errs = append(errs, err)
			continue
		}
		n++
	}
	return n, errors.Join(errs...)
}
