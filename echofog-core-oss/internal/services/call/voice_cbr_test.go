package call

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/internal/testutil"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// CALL-VOICE-CBR: with the constant bitrate, neither the size of a voice packet nor the times and sizes of the
// speaking indicator may follow speech.

// answerWith is the answer of the window as far as the core reads it: the parameters of the microphone line.
func answerWith(mic string) string {
	return "v=0\r\ns=-\r\nm=audio 9 UDP/TLS/RTP/SAVPF 111 118\r\na=mid:0\r\na=rtpmap:111 opus/48000/2\r\na=fmtp:111 " + mic +
		"\r\na=rtpmap:118 opus/48000\r\na=fmtp:118 cbr=1\r\nm=video 9 UDP/TLS/RTP/SAVPF 102\r\na=mid:1\r\n"
}

const (
	constantAnswer = "minptime=10;useinbandfec=1;cbr=1;usedtx=0;maxaveragebitrate=24000"
	savingAnswer   = "minptime=10;useinbandfec=1"
)

func TestTheAnswerSaysWhetherTheVoiceIsConstant(t *testing.T) {
	require.True(t, voiceConstantIn(answerWith(constantAnswer)))
	require.False(t, voiceConstantIn(answerWith(savingAnswer)), "the whisper payload type does not speak for the microphone")
	require.False(t, voiceConstantIn(answerWith("cbr=0")))
	require.False(t, voiceConstantIn(""))

	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	a := nodes[0]
	require.False(t, a.cm.voiceConstant.Load())
	_ = a.cm.SubmitBridgeAnswer(answerWith(constantAnswer)) // no offer was made, so the bridge refuses it
	require.True(t, a.cm.voiceConstant.Load())
	_ = a.cm.SubmitBridgeAnswer(answerWith(savingAnswer))
	require.False(t, a.cm.voiceConstant.Load())
	_ = a.cm.SubmitBridgeAnswer(answerWith(constantAnswer))
	require.NoError(t, a.cm.LeaveRoom())
	require.False(t, a.cm.voiceConstant.Load(), "the next call says it anew")
}

// opusFrame reads a packet of one frame in the code 3 form of RFC 6716 §3.2.5 (or code 0) and gives the frame.
func opusFrame(t *testing.T, p []byte) []byte {
	t.Helper()
	require.NotEmpty(t, p)
	require.Equal(t, opusSilence[0]>>2, p[0]>>2, "configuration and channels of the silence frame")
	if p[0]&3 == 0 {
		return p[1:]
	}
	require.EqualValues(t, 3, p[0]&3)
	require.Zero(t, p[1]&0x80, "constant frame size")
	require.EqualValues(t, 1, p[1]&0x3F, "one frame")
	rest, padding := p[2:], 0
	if p[1]&0x40 != 0 {
		for {
			b := int(rest[0])
			rest = rest[1:]
			if b < 255 {
				padding += b
				break
			}
			padding += 254
		}
	}
	require.GreaterOrEqual(t, len(rest), padding)
	for _, b := range rest[len(rest)-padding:] {
		require.Zero(t, b)
	}
	return rest[:len(rest)-padding]
}

func TestSilenceIsPaddedToTheLengthOfTheVoiceFrame(t *testing.T) {
	for n := 3; n <= 1275; n++ {
		p := silenceOfLength(n)
		require.Len(t, p, n)
		require.Equal(t, opusSilence[1:], opusFrame(t, p), "length %d", n)
	}
	require.Equal(t, opusSilence, silenceOfLength(1), "nothing shorter than the silence frame")
}

func TestVoicePacketsAreOneSizeInSpeechWhisperAndSilence(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	a, b := nodes[0], nodes[1]
	_ = a.cm.SubmitBridgeAnswer(answerWith(constantAnswer))

	// what a constant bitrate encoder gives: 60 bytes, speaking or not
	quiet := append([]byte{0xF8}, make([]byte, 59)...)
	require.NoError(t, a.cm.PublishAudio(rtpPacket(300, 0, speech(60))))
	a.cm.SetWhispering(true)
	require.NoError(t, a.cm.PublishAudio(rtpPacket(301, 960, speech(60))))
	a.cm.SetWhispering(false)
	require.NoError(t, a.cm.PublishAudio(rtpPacket(302, 1920, quiet)))

	require.Eventually(t, func() bool { return len(rawAudio(b)) >= 3 }, testutil.Slow(5*time.Second), 10*time.Millisecond)
	got := map[uint16][]byte{}
	for _, raw := range rawAudio(b) {
		require.Len(t, raw, len(rtpPacket(300, 0, speech(60))), "one size on the way too")
		p := parseRTP(t, raw)
		got[p.SequenceNumber] = p.Payload
	}
	require.Equal(t, speech(60), got[300])
	require.Equal(t, opusSilence[1:], opusFrame(t, got[301]), "no speech while whispering")
	require.Equal(t, quiet, got[302])
}

type vadSent struct {
	at       time.Time
	size     int
	speaking bool
}

// watchVAD records the speaking indicators that a sends to b.
func watchVAD(m *mesh, a, b *testNode) func() []vadSent {
	var mu sync.Mutex
	var got []vadSent
	m.mu.Lock()
	m.tap = func(from, to types.PeerID, k transport.Kind, payload []byte) {
		if from != a.id || to != b.id {
			return
		}
		env, err := signaling.DecodeSignal(b.cm.peekSignal(from, payload))
		if err != nil || env.Action != signaling.ActionVADState || env.Sender != a.id {
			return
		}
		var v signaling.VADPayload
		if decodePayload(env.Payload, &v) != nil {
			return
		}
		mu.Lock()
		got = append(got, vadSent{time.Now(), len(env.Payload), v.Speaking})
		mu.Unlock()
	}
	m.mu.Unlock()
	return func() []vadSent {
		mu.Lock()
		defer mu.Unlock()
		return append([]vadSent(nil), got...)
	}
}

func TestTheSpeakingIndicatorGoesOnATimerInOneSize(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	a, b := nodes[0], nodes[1]
	sent := watchVAD(m, a, b)
	_ = a.cm.SubmitBridgeAnswer(answerWith(constantAnswer))

	require.Eventually(t, func() bool { return len(sent()) >= 2 }, testutil.Slow(5*time.Second), 10*time.Millisecond, "sent without a word from the window")
	start := len(sent())
	// the window reports many changes in a moment: none of them is a packet of its own
	for i := 0; i < 50; i++ {
		a.cm.SetVADState(i%2 == 0, -30)
	}
	a.cm.SetVADState(true, -30)
	require.LessOrEqual(t, len(sent())-start, 1)
	require.Eventually(t, func() bool { s := sent(); return s[len(s)-1].speaking }, testutil.Slow(2*time.Second), 10*time.Millisecond, "the change did not go with the next tick")
	time.Sleep(1100 * time.Millisecond)
	a.cm.SetVADState(false, 0)
	require.Eventually(t, func() bool { s := sent(); return !s[len(s)-1].speaking }, testutil.Slow(2*time.Second), 10*time.Millisecond)
	a.cm.SetVADState(true, -30)
	a.cm.SetWhispering(true)
	from := len(sent())
	require.Eventually(t, func() bool { return len(sent()) >= from+2 }, testutil.Slow(3*time.Second), 10*time.Millisecond)
	require.False(t, sent()[from+1].speaking, "a whisperer is not shown as speaking")

	all := sent()
	for i, s := range all {
		require.Equal(t, all[0].size, s.size, "packet %d, speaking %v", i, s.speaking)
	}
	mean := all[len(all)-1].at.Sub(all[0].at) / time.Duration(len(all)-1)
	require.InDelta(t, float64(vadInterval), float64(mean), float64(120*time.Millisecond), "%d packets", len(all))
}

func TestSavingTrafficKeepsTheIndicatorOnChanges(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	a, b := nodes[0], nodes[1]
	sent := watchVAD(m, a, b)
	_ = a.cm.SubmitBridgeAnswer(answerWith(savingAnswer))

	a.cm.SetVADState(true, -30)
	a.cm.SetVADState(false, 0)
	require.Eventually(t, func() bool { return len(sent()) == 2 }, testutil.Slow(2*time.Second), 10*time.Millisecond)
	time.Sleep(1200 * time.Millisecond)
	require.Len(t, sent(), 2)
}
