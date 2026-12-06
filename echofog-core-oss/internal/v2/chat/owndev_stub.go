package chat

import (
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// SendOwn queues m for the other devices of this account.
func (s *Service) SendOwn(m *chatpb.PersonalMessageProto, life time.Duration) int { return 0 }
