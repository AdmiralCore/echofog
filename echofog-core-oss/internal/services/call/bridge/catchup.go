//go:build !android && !ios

package bridge

import "time"

const (
	catchUpSwitch   = "ECHOFOG_VIEW_CATCHUP"
	playoutDelayURI = "http://www.webrtc.org/experiments/rtp-hdrext/playout-delay"
	catchUpPulse    = 2 * time.Second
	catchUpGap      = 10 * time.Second
)

// CatchUp asks the window to drop the extra delay of the picture on one playback slot.
func (b *LocalMediaBridge) CatchUp(slotID string) bool { return false }
