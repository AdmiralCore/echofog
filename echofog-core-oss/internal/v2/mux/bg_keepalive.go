package mux

import "time"

// Background keepalive (platforms.md §2): a phone in the background keeps the path to its anchor
// alive with as few radio wake-ups as the NAT allows. The interval starts at bgKeepaliveStart and
// grows by bgKeepaliveGrow after each PING that was answered (the NAT kept the mapping through the
// whole idle gap), up to bgKeepaliveCap; a PING that was not answered gives the last interval that
// worked back, and the growth restarts from the start.
const (
	bgKeepaliveStart = 25 * time.Second
	bgKeepaliveCap   = 120 * time.Second
)

// bgKeepalive is the adaptive interval of one session in the background.
type bgKeepalive struct {
	cur time.Duration
}

// next is the idle gap after which the next PING goes.
func (b *bgKeepalive) next() time.Duration { return 0 }

// answered records a PING that came back after an idle gap of d.
func (b *bgKeepalive) answered(d time.Duration) {}

// lost records a PING that was not answered after an idle gap of d.
func (b *bgKeepalive) lost(d time.Duration) {}
