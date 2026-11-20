package call

import "github.com/echofog/echofog-core/internal/services/call/door"

// Bounds a coordinator and a member keep on what one peer can make the call hold (SEC-CALL-2). Past a bound the
// request is dropped and counted (BoundDrops); nobody is disconnected for it.
const (
	// maxStreamsPerMember bounds the streams (and their announcements) one broadcaster has in a call: a screen and a
	// camera are two, and a few more leave room for a stream being replaced.
	maxStreamsPerMember = 8
	// maxCallMembers bounds the members of a call without a door as the door bounds its seats (services.md 9.4).
	maxCallMembers = door.MaxSeats
)

// BoundDrops counts what was dropped at a bound: a stream or an announcement past maxStreamsPerMember, a join past
// maxCallMembers.
func (m *CallManager) BoundDrops() uint64 { return m.boundDrops.Load() }
