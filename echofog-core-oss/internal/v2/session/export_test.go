package session

import (
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// ControlSessionForTest is the control frames of one session with the peer: each call of the result is one frame.
func (c *Control) ControlSessionForTest(peer [32]byte) func(frame.Frame) {
	src := newControlSource(peer)
	return func(f frame.Frame) { c.handle(src, f) }
}

// CountVerifiesForTest counts the signatures of pushed cards the handler checks.
func (c *Control) CountVerifiesForTest(n *int) {
	verify := c.verify
	c.verify = func(env []byte, now time.Time) (*objects.Card, error) {
		*n++
		return verify(env, now)
	}
}
