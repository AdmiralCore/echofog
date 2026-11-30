package access

import (
	"context"
	"errors"
	"time"
)

// The manager of a node without a listener (drafts/reach-card.md §2-§5): its invitation cards carry no
// address and no masking key, because the only way to the node is a circuit through its entry node.

// Limits of a node without a listener (drafts/reach-card.md §3, §4).
const (
	// StandingEntries is how many people can enter by one standing contact invitation.
	StandingEntries = 64
	// StandingRenewBefore: a new standing invitation is made when the current one has less left.
	StandingRenewBefore = 7 * 24 * time.Hour
	// MaxPendingContacts is how many redeemers the user has not accepted may hold a pass at once.
	MaxPendingContacts = 16
	// MaxNewPendingPerHour bounds the new passes of such redeemers.
	MaxNewPendingPerHour = 8
	// PendingTTL is how long such a pass lives unless the redeemer is accepted.
	PendingTTL = 7 * 24 * time.Hour
)

var errTODO = errors.New("access: not implemented")

// NoListener reports a manager of a node without a listener.
func (m *Manager) NoListener() bool { return false }

// StandingInvite returns the standing contact invitation, making one when needed.
func (m *Manager) StandingInvite(ctx context.Context) (Info, error) { return Info{}, errTODO }

// RevokeStanding revokes every standing contact invitation.
func (m *Manager) RevokeStanding(ctx context.Context) error { return errTODO }

// Grant returns the personal pass this node gives to the contact node it opened a session with.
func (m *Manager) Grant(ctx context.Context, node, device [32]byte) (Info, error) {
	return Info{}, errTODO
}

// Pass returns one pass.
func (m *Manager) Pass(id PassID) (Info, bool) { return Info{}, false }

// Reachable lists the passes that must be reachable through the entry node now, the most important first.
func (m *Manager) Reachable() []Info { return nil }

// Promote gives the full term to the pending passes whose contact the user has accepted since.
func (m *Manager) Promote() error { return errTODO }
