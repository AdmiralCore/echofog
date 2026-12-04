//go:build !android && !ios

package bridge

import (
	"os"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// "Catch up with the live picture". After a bad patch of the network the window's engine can keep a viewer's picture
// later than it was asked to for a minute and more, and the page has no way to ask it down: a lower buffer target and
// a higher one both bring the same delay back. The one thing measured to take it away is a short word on the link
// itself: the playout-delay header extension saying "show at once", and then saying "no cap" again. How long the
// picture is held otherwise stays with the page (jitterBufferTarget). Off unless the switch is set.
const (
	catchUpSwitch   = "ECHOFOG_VIEW_CATCHUP"
	playoutDelayURI = "http://www.webrtc.org/experiments/rtp-hdrext/playout-delay"
	catchUpPulse    = 2 * time.Second
	catchUpGap      = 10 * time.Second
	// playoutNoCap is the largest delay of the extension that the page's own targets never reach, in its 10 ms units.
	playoutNoCap = 4000
)

func catchUpWanted() bool { return os.Getenv(catchUpSwitch) == "1" }

// registerPlayoutDelay offers the extension on the video lines of the link.
func registerPlayoutDelay(me *webrtc.MediaEngine) error {
	return me.RegisterHeaderExtension(webrtc.RTPHeaderExtensionCapability{URI: playoutDelayURI}, webrtc.RTPCodecTypeVideo,
		webrtc.RTPTransceiverDirectionSendonly)
}

// CatchUp asks the window to drop the extra delay of the picture on one playback slot: for catchUpPulse its packets
// say "show at once". false: the switch is off, nothing plays there, the window did not take the extension, or the
// slot was asked less than catchUpGap ago.
func (b *LocalMediaBridge) CatchUp(slotID string) bool {
	if !b.catchUp {
		return false
	}
	b.mu.Lock()
	var s *slot
	for _, v := range b.video {
		if v.id == slotID {
			s = v
		}
	}
	b.mu.Unlock()
	if s == nil {
		return false
	}
	// the id is what this link's answer agreed to; the sender has a lock of its own, so it is read outside ours
	var id int
	for _, e := range s.sender.GetParameters().HeaderExtensions {
		if e.URI == playoutDelayURI {
			id = e.ID
		}
	}
	if id <= 0 || id > 14 {
		return false
	}
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()
	if s.owner == "" || (!s.pulsedAt.IsZero() && now.Sub(s.pulsedAt) < catchUpGap) {
		return false
	}
	s.playoutID, s.pulsedAt = uint8(id), now
	b.log.Info("Asked the window to catch up with the live picture", "slot", s.id, "stream", shortHex(s.owner))
	return true
}

// playout writes the playout delay into a packet of a slot that was ever pulsed. The engine keeps the last value it
// was told, so after the pulse every packet says "no cap": a pulse whose end got no packet is still taken back by the
// next one.
func (s *slot) playout(p *rtp.Packet, now time.Time) {
	if s.playoutID == 0 {
		return
	}
	pd := rtp.PlayoutDelayExtension{MaxDelay: playoutNoCap}
	if now.Sub(s.pulsedAt) < catchUpPulse {
		pd.MaxDelay = 0
	}
	raw, err := pd.Marshal()
	if err != nil {
		return
	}
	p.Header.Extension = true
	p.Header.ExtensionProfile = rtp.ExtensionProfileOneByte
	_ = p.Header.SetExtension(s.playoutID, raw) // a one-byte id of 1..14 and 3 bytes always fit
}
