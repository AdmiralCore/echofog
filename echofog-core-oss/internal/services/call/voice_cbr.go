package call

// The constant bitrate of the voice (CALL-VOICE-CBR). The window's encoder makes every frame one size, so that the
// size of a voice packet does not show speech; the core keeps to it where it speaks of speech itself: the silence of a
// whisper is as long as the frame it replaces, and the speaking indicator goes on a timer in one size instead of at
// every change. With "save traffic" the window asks for none of it, and the core does as before.

import (
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/signaling"
)

// vadInterval is how often the speaking indicator goes with a constant voice; a change goes with the next one.
const vadInterval = 500 * time.Millisecond

// voiceConstantIn reads from the window's answer whether its microphone encodes at a constant bitrate: cbr=1 on the
// first payload type of the first audio line (the whisper's payload type says nothing of the microphone).
func voiceConstantIn(sdp string) bool {
	first, inAudio := "", false
	for _, line := range strings.Split(sdp, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "m=") {
			if inAudio {
				break
			}
			if f := strings.Fields(line); len(f) > 3 && f[0] == "m=audio" {
				inAudio, first = true, f[3]
			}
			continue
		}
		if params, ok := strings.CutPrefix(line, "a=fmtp:"+first+" "); inAudio && ok {
			for _, p := range strings.Split(params, ";") {
				if strings.TrimSpace(p) == "cbr=1" {
					return true
				}
			}
		}
	}
	return false
}

// silenceOfLength is the silence frame as an Opus packet of n bytes (padding of RFC 6716 §3.2.5); n below its own
// three bytes gives the frame as it is.
func silenceOfLength(n int) []byte {
	if n <= len(opusSilence) {
		return opusSilence
	}
	frame := opusSilence[1:]
	p := make([]byte, 2, n)
	p[0] = opusSilence[0] | 3 // code 3: the next byte counts the frames
	p[1] = 1
	if rem := n - len(p) - len(frame); rem > 0 {
		// each length byte 255 stands for 254 bytes of padding and another length byte
		p[1] |= 0x40
		k := (rem + 254) / 255
		for i := 1; i < k; i++ {
			p = append(p, 255)
		}
		p = append(p, byte(rem-255*(k-1)-1))
	}
	p = append(p, frame...)
	return p[:n] // the padding is the zeros up to n
}

// vadPad makes the two states of the indicator one length in JSON: "false" is a letter longer than "true".
func vadPad(speaking bool) string {
	if speaking {
		return "00"
	}
	return "0"
}

// vadTickLocked sends the speaking indicator when its time has come. A listener of a stage sends none: it does not
// speak, and there can be many of them.
func (m *CallManager) vadTickLocked(room *ActiveRoomState, now time.Time) {
	if !m.voiceConstant.Load() || m.stageMuted.Load() || now.Before(room.vadDue.Add(-tickInterval/2)) {
		return
	}
	// the times keep their step whatever the room's tick does; after a gap they start again from now
	if room.vadDue = room.vadDue.Add(vadInterval); room.vadDue.Before(now) {
		room.vadDue = now.Add(vadInterval)
	}
	speaking := room.vadSpeaking && !m.whispering.Load()
	m.floodLocked(room, signaling.ActionVADState, signaling.VADPayload{Speaker: m.selfID, Speaking: speaking, Pad: vadPad(speaking)})
}
