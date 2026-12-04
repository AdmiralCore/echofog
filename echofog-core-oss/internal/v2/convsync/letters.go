package convsync

import (
	"context"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// Letters sends a letter into the space queue of a member; *chat.Service does.
type Letters interface {
	SendMember(ctx context.Context, to chat.MemberAddress, m *chatpb.PersonalMessageProto) error
}

// MailLimit is the group size up to which an author writes an event to every member who is away.
const MailLimit = 100

// Member says whether the account with this key shares a space with this node.
func (e *Engine) Member(pub [32]byte) bool { return false }

// TakeMember takes what a letter of a member carries.
func (e *Engine) TakeMember(ctx context.Context, pub [32]byte, m *chatpb.PersonalMessageProto) error {
	return nil
}

// Start begins the rounds of comparisons.
func (e *Engine) Start() {}

// Stop ends them.
func (e *Engine) Stop() {}

// SyncSpace compares one space with a few of its members now.
func (e *Engine) SyncSpace(c convlog.Conv) {}
