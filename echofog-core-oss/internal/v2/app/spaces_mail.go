package app

import (
	"context"
	"fmt"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/keys"
)

// The mail of the spaces: events and comparisons go to the members who are away through their space
// queues, and the spaces are compared by the clock (convsync). The app hands the letters that come to
// the same checks as a message of a session.

// GroupPhotoMax is the largest picture of a group: with its event it fits one letter to a member.
const GroupPhotoMax = 47 << 10

// ErrPhotoTooBig is a picture of a group above GroupPhotoMax.
var ErrPhotoTooBig = fmt.Errorf("%w: the picture of a group takes at most %d KiB after compression", ErrRequest, GroupPhotoMax>>10)

// spaceMail is the part of the conversation engine that the mail of the spaces needs.
type spaceMail interface {
	Member(pub [32]byte) bool
	Admits(pub [32]byte, m *chatpb.PersonalMessageProto) bool
	Heard(ctx context.Context, pub [32]byte)
	Reach(ctx context.Context, node [32]byte)
	SyncSpace(c convlog.Conv)
	Start()
	Stop()
}

func (a *App) spaceMail() (spaceMail, bool) {
	m, ok := a.cfg.Convs.(spaceMail)
	return m, ok
}

// SpaceLetters is the app's side of the letters of the members of spaces: a chat.MemberHandler and a
// chat.Reacher.
type SpaceLetters struct{ a *App }

// SpaceLetters is what the runtime hands the letters of members to.
func (a *App) SpaceLetters() SpaceLetters { return SpaceLetters{a} }

// Member says whether the account with this key shares a space with this node.
func (l SpaceLetters) Member(pub [32]byte) bool {
	m, ok := l.a.spaceMail()
	return ok && m.Member(pub)
}

// TakeMember takes what a letter to this node as a member carries; an error asks for it again.
func (l SpaceLetters) TakeMember(ctx context.Context, pub [32]byte, pm *chatpb.PersonalMessageProto) error {
	m, ok := l.a.spaceMail()
	if ok && l.a.isCallWire(pm) {
		if m.Member(pub) {
			m.Heard(ctx, pub)
			l.a.takeRoomLetter(ctx, pub, pm)
		}
		return nil
	}
	if !ok || !m.Admits(pub, pm) {
		return nil
	}
	m.Heard(ctx, pub)
	_, err := l.a.TakeIncoming(ctx, keys.New(keys.Ed25519, pub[:]).ID(), pm)
	return err
}

// RetryLetters sends the letters that wait for the card of an anchor: the node calls it when one comes.
func (l SpaceLetters) RetryLetters() {
	if m, ok := l.a.cfg.Convs.(interface{ RetryLetters() }); ok {
		m.RetryLetters()
	}
}

// MemberAddressOf is where a letter reaches a member (chat.MemberAddresser).
func (l SpaceLetters) MemberAddressOf(pub [32]byte) (chat.MemberAddress, bool) {
	if m, ok := l.a.cfg.Convs.(chat.MemberAddresser); ok {
		return m.MemberAddressOf(pub)
	}
	return chat.MemberAddress{}, false
}

// Reach looks for a newer address of an account in the spaces shared with it (chat.Reacher).
func (l SpaceLetters) Reach(ctx context.Context, node [32]byte) {
	if m, ok := l.a.spaceMail(); ok {
		m.Reach(ctx, node)
	}
}

func (a *App) startSpaceRounds() {
	if m, ok := a.spaceMail(); ok {
		m.Start()
	}
}

func (a *App) stopSpaceRounds() {
	if m, ok := a.spaceMail(); ok {
		m.Stop()
	}
}

// spaceOpened compares a space that is being read with some of its members, aside.
func (a *App) spaceOpened(c convlog.Conv) {
	if m, ok := a.spaceMail(); ok && c.Kind == convlog.KindGroup && a.running.Load() {
		go m.SyncSpace(c)
	}
}
