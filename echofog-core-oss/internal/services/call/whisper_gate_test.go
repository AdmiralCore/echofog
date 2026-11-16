package call

import (
	"bytes"
	"sync"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/bridge"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// opusSilence is the Opus frame the core puts in place of speech while a whisper is going on.
var opusSilence = []byte{0xF8, 0xFF, 0xFE}

func rtpPacket(seq uint16, ts uint32, payload []byte) []byte {
	p := rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: 111, SequenceNumber: seq, Timestamp: ts, SSRC: 0x1234}, Payload: payload}
	raw, err := p.Marshal()
	if err != nil {
		panic(err)
	}
	return raw
}

func speech(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(0x40 + i%50)
	}
	return b
}

// rawAudio returns the audio payloads the room delivered at nd.
func rawAudio(nd *testNode) [][]byte {
	nd.log.mu.Lock()
	defer nd.log.mu.Unlock()
	out := make([][]byte, len(nd.log.raw))
	copy(out, nd.log.raw)
	return out
}

func parseRTP(t *testing.T, raw []byte) rtp.Packet {
	t.Helper()
	var p rtp.Packet
	require.NoError(t, p.Unmarshal(raw))
	return p
}

// R33: while a whisper is going on, whatever the UI sends as the microphone, the room gets Opus silence; the header
// (sequence, timestamp) is kept so the receivers' jitter buffers see no gap. It returns when the whisper ends.
func TestWhisperingKeepsSpeechOutOfTheRoom(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	a, b := nodes[0], nodes[1]

	a.cm.SetWhispering(true)
	for i := 0; i < 10; i++ {
		require.NoError(t, a.cm.PublishAudio(rtpPacket(uint16(100+i), uint32(960*i), speech(60))))
	}
	require.Eventually(t, func() bool { return len(rawAudio(b)) >= 10 }, 5*time.Second, 10*time.Millisecond)
	for _, raw := range rawAudio(b) {
		p := parseRTP(t, raw)
		require.Equal(t, opusSilence, p.Payload, "speech payload reached the room while whispering")
		require.GreaterOrEqual(t, p.SequenceNumber, uint16(100))
		require.Less(t, p.SequenceNumber, uint16(110))
	}

	a.cm.SetWhispering(false)
	require.NoError(t, a.cm.PublishAudio(rtpPacket(120, 9600, speech(60))))
	require.Eventually(t, func() bool {
		for _, raw := range rawAudio(b) {
			if p := parseRTP(t, raw); p.SequenceNumber == 120 {
				return bytes.Equal(p.Payload, speech(60))
			}
		}
		return false
	}, 5*time.Second, 10*time.Millisecond, "the microphone did not come back after the whisper")
}

// A packet that is not RTP cannot be turned into silence: while whispering it is dropped, never forwarded.
func TestWhisperingDropsWhatIsNotRTP(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	a, b := nodes[0], nodes[1]
	a.cm.SetWhispering(true)
	require.NoError(t, a.cm.PublishAudio(speech(40)))
	time.Sleep(300 * time.Millisecond)
	for _, raw := range rawAudio(b) {
		require.NotEqual(t, speech(40), raw, "a non-RTP payload reached the room while whispering")
	}
}

// R33 / R34 / R41 / R43: every road of the microphone into the room goes through the gate, and a role that is not the
// microphone never reaches the room dispatcher.
func TestRolesAndTheGate(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	a, b := nodes[0], nodes[1]

	// the mic role while whispering: silence
	a.cm.SetWhispering(true)
	a.cm.onBridgeRTP(bridge.RoleMic, rtpPacket(200, 0, speech(60)))
	// R41: the whisper role never reaches PublishAudio, whether or not a whisper is going on
	a.cm.onBridgeRTP(bridge.RoleWhisper, rtpPacket(201, 960, speech(60)))
	a.cm.SetWhispering(false)
	a.cm.onBridgeRTP(bridge.RoleWhisper, rtpPacket(202, 1920, speech(60)))
	// R43: an unknown role is dropped
	a.cm.onBridgeRTP("bogus", rtpPacket(203, 2880, speech(60)))
	// and the mic role, with the gate off, goes through as before
	a.cm.onBridgeRTP(bridge.RoleMic, rtpPacket(204, 3840, speech(60)))

	require.Eventually(t, func() bool {
		for _, raw := range rawAudio(b) {
			if parseRTP(t, raw).SequenceNumber == 204 {
				return true
			}
		}
		return false
	}, 5*time.Second, 10*time.Millisecond)
	seen := map[uint16][]byte{}
	for _, raw := range rawAudio(b) {
		p := parseRTP(t, raw)
		seen[p.SequenceNumber] = p.Payload
	}
	require.Equal(t, opusSilence, seen[200], "the mic role leaked speech during the whisper")
	for _, seq := range []uint16{201, 202, 203} {
		_, got := seen[seq]
		require.False(t, got, "RTP %d of a role that is not the microphone reached the room", seq)
	}
	require.Equal(t, speech(60), seen[204])
}

type speakerLog struct {
	mu  sync.Mutex
	ev  []bool
	who []types.PeerID
}

func (s *speakerLog) cb(p types.PeerID, speaking bool, _ float32) {
	s.mu.Lock()
	s.ev = append(s.ev, speaking)
	s.who = append(s.who, p)
	s.mu.Unlock()
}

func (s *speakerLog) any(v bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.ev {
		if e == v {
			return true
		}
	}
	return false
}

func (s *speakerLog) n() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.ev) }

// R18: the room's speaking indicator is the flooded vad_state; while whispering the core says "not speaking" whatever
// the UI says, to the room and to its own screen.
func TestWhisperingForcesTheSpeakingIndicatorOff(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	a, b := nodes[0], nodes[1]
	var atB, atA speakerLog
	b.cm.OnActiveSpeaker = atB.cb
	a.cm.OnActiveSpeaker = atA.cb

	// control: with no whisper the indicator reaches the room
	a.cm.SetVADState(true, -20)
	require.Eventually(t, func() bool { return atB.any(true) }, 5*time.Second, 10*time.Millisecond, "the control vad_state did not arrive")

	a.cm.SetWhispering(true)
	before := atB.n()
	for i := 0; i < 5; i++ {
		a.cm.SetVADState(true, -10) // a UI that did not mute its level meter
	}
	time.Sleep(300 * time.Millisecond)
	atB.mu.Lock()
	for _, e := range atB.ev[before:] {
		require.False(t, e, "the room was told that the whisperer is speaking")
	}
	atB.mu.Unlock()
	atA.mu.Lock()
	// after the first whisper-time call, the node's own callback must never say true again
	n := len(atA.ev)
	atA.mu.Unlock()
	for i := 0; i < 3; i++ {
		a.cm.SetVADState(true, -10)
	}
	atA.mu.Lock()
	for _, e := range atA.ev[n:] {
		require.False(t, e, "the node's own screen was told that it is speaking while whispering")
	}
	atA.mu.Unlock()
}
