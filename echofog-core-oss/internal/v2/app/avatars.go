package app

import (
	"context"
	"encoding/hex"
	"errors"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// The pose set of a member (MSG-AVA-1, docs/protocol/v2/avatars-live.md): the pictures that other members' screens
// switch between while the member speaks. A pose is a record of the group's log; nothing that comes from sound is sent.

var (
	// ErrAvatarBad reports a pose that breaks a limit: a format, a size, a slot.
	ErrAvatarBad = errors.New("app: bad avatar pose")
	// ErrAvatarFull reports an author whose pose records in the group's log have run out.
	ErrAvatarFull = errors.New("app: too many avatar records")
)

// AvatarEntry is the poses of one member (a node ID); an empty slot is nil.
type AvatarEntry struct {
	Node  string
	Poses [convlog.MaxAvatarPoses][]byte
}

func avatarErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, convlog.ErrBadAvatar):
		return ErrAvatarBad
	case errors.Is(err, convlog.ErrQuota):
		return ErrAvatarFull
	}
	return rightErr(err)
}

// GroupAvatars is the pose sets of the members of a group that have any (the group's own, this member's too).
func (a *App) GroupAvatars(id string) ([]AvatarEntry, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return nil, err
	}
	l := cv.Log()
	if !l.Participant(c, l.Self()) {
		return nil, ErrNoGroup
	}
	var out []AvatarEntry
	for _, m := range l.Members(c) {
		set := l.AvatarSet(c, m.Peer)
		e := AvatarEntry{Poses: set.Poses}
		if len(set.Poses[0]) == 0 { // a set without its first pose shows the ordinary avatar
			continue
		}
		e.Node, _ = a.NodeOfPeer(hex.EncodeToString(m.Peer[:]))
		if e.Node == "" {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

// GroupAvatarPose sets one pose of this member in a group (an empty image takes it away). The group's members check
// it again when it arrives.
func (a *App) GroupAvatarPose(ctx context.Context, id string, slot int, img []byte) error {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	l := cv.Log()
	if l.Closed(c) {
		return ErrGroupClosed
	}
	raw, _, err := l.AppendAvatarPose(c, slot, img)
	if err != nil {
		return avatarErr(err)
	}
	a.publishGroup(ctx, cv, c, raw)
	return nil
}
