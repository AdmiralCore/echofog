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
			e.letter(c, to, pm, unsent)
			return true
		}
	}
	return false
}

// Presence says what is known of a member of the space c: whether it holds a session, and whether it is seen
// in the network - a session, or a letter of it stored in our queue within SeenFor, as for the comparisons. ok
// is false where nothing is written into queues.
func (e *Engine) Presence(c convlog.Conv, node [32]byte) (live, seen, ok bool) {
	if e.cfg.Letters == nil {
		return false, false, false
	}
	if e.live(node) {
		return true, true, true
	}
	for pub, to := range e.addresses(c) {
		if to.Node == node {
			now := e.clock()
			e.mu.Lock()
			defer e.mu.Unlock()
			at, heard := e.rounds.seen[pub]
			return false, heard && now.Sub(at) <= SeenFor, true
		}
	}
	return false, false, true
}
