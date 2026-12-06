package convsync

import (
	"context"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// OwnCopyPrefix opens the metadata of a copy of an outgoing message for the other devices of the account.
const OwnCopyPrefix = "fogself1:"

// Own writes to the other devices of this account.
type Own interface {
	SendOwn(m *chatpb.PersonalMessageProto, life time.Duration) int
}

// TakeOwn takes a copy.
func (e *Engine) TakeOwn(ctx context.Context, pm *chatpb.PersonalMessageProto) (bool, error) {
	return false, nil
}
