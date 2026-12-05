package chat

import (
	"context"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// SendSpace queues an event or a comparison of a space for the account to.
func (s *Service) SendSpace(ctx context.Context, to [32]byte, m *chatpb.PersonalMessageProto) ([16]byte, error) {
	return s.Send(ctx, to, m)
}

// SpaceWait is how long an open session is waited for with an event of a space before the letter
// takes the ordinary way.
const SpaceWait = 3 * time.Second
