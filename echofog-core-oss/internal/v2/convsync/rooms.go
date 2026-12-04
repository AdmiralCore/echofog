package convsync

import (
	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// SendRoom writes an announcement of a voice room into the queue of the member for the space c, aside. It
// reports false when the log of the space names no such queue; unsent is called should no anchor take it.
func (e *Engine) SendRoom(c convlog.Conv, node [32]byte, pm *chatpb.PersonalMessageProto, unsent func()) bool {
	for _, to := range e.addresses(c) {
		if to.Node == node {
			e.letter(to, pm, unsent)
			return true
		}
	}
	return false
}
