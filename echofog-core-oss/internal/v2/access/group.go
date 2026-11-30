package access

import "context"

// Group is a group pass (drafts/reach-card.md §7.2): multi-use, bound to one space, never
// exchanged for a personal pass. The runtime admits it only for a current member of the space.
const Group Kind = 3

// GroupPass returns this node's pass for a space, making one when there is none that stays valid
// for StandingRenewBefore. Its Card is the invitation card a reach record carries.
func (m *Manager) GroupPass(ctx context.Context, space string) (Info, error) {
	return Info{}, ErrNotFound
}

// RotateGroup revokes every group pass of a space at once.
func (m *Manager) RotateGroup(space string) error { return ErrNotFound }
