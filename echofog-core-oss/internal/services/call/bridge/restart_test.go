//go:build !android && !ios

package bridge

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/pion/logging"
	"github.com/pion/rtp"
	"github.com/pion/transport/v5/vnet"
	"github.com/pion/webrtc/v4"
	"github.com/stretchr/testify/require"
)

// uiNetwork is the network between the bridge and the page, which a test can cut.
type uiNetwork struct {
	cut      atomic.Bool
	core, ui *vnet.Net
}

func newUINetwork(t *testing.T) *uiNetwork {
	t.Helper()
	router, err := vnet.NewRouter(&vnet.RouterConfig{CIDR: "10.77.0.0/24", LoggerFactory: logging.NewDefaultLoggerFactory()})
	require.NoError(t, err)
	n := &uiNetwork{}
	n.core, err = vnet.NewNet(&vnet.NetConfig{StaticIPs: []string{"10.77.0.1"}})
	require.NoError(t, err)
	n.ui, err = vnet.NewNet(&vnet.NetConfig{StaticIPs: []string{"10.77.0.2"}})
	require.NoError(t, err)
	require.NoError(t, router.AddNet(n.core))
	require.NoError(t, router.AddNet(n.ui))
	router.AddChunkFilter(func(vnet.Chunk) bool { return !n.cut.Load() })
	require.NoError(t, router.Start())
	t.Cleanup(func() { _ = router.Stop() })
	return n
}

// quick makes a lost link show within the test's patience.
func quick(n *vnet.Net) func(*webrtc.SettingEngine) {
	return func(s *webrtc.SettingEngine) {
		s.SetNet(n)
		s.SetICETimeouts(time.Second, 2*time.Second, 200*time.Millisecond)
	}
}

// The link between the core and the page broke during a call (a change of the computer's network)
// and stayed broken until the user left: no microphone, no voices. The bridge comes back on the
// same connection, with the same tracks, within three seconds of being asked (CALL-RELAY-1).
func TestBridgeComesBackAfterTheLinkToThePageBreaks(t *testing.T) {
	for _, tc := range []struct {
		name  string
		until webrtc.ICEConnectionState
	}{
		{"while disconnected", webrtc.ICEConnectionStateDisconnected},
		{"after it failed", webrtc.ICEConnectionStateFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			network := newUINetwork(t)
			var mics, whispers atomic.Int64
			var mu sync.Mutex
			var states []bool
			b, err := NewLocalMediaBridge(Options{
				OnLocalRTP: func(role string, _ []byte) {
					switch role {
					case RoleMic:
						mics.Add(1)
					case RoleWhisper:
						whispers.Add(1)
					}
				},
				OnState:  func(up bool) { mu.Lock(); states = append(states, up); mu.Unlock() },
				settings: quick(network.core),
			})
			require.NoError(t, err)
			defer b.Close()
			last := func() (bool, int) {
				mu.Lock()
				defer mu.Unlock()
				if len(states) == 0 {
					return false, 0
				}
				return states[len(states)-1], len(states)
			}

			offer, err := b.CreateOffer()
			require.NoError(t, err)
			ui, answer := newFakeUI(t, offer, quick(network.ui))
			defer ui.pc.Close()
			require.NoError(t, b.SetRemoteAnswer(answer))

			stop := make(chan struct{})
			defer close(stop)
			go func() {
				tick := time.NewTicker(20 * time.Millisecond)
				defer tick.Stop()
				for seq := uint16(0); ; seq++ {
					select {
					case <-stop:
						return
					case <-tick.C:
						_ = ui.mic.WriteRTP(&rtp.Packet{Header: rtp.Header{Version: 2, SequenceNumber: seq,
							Timestamp: uint32(seq) * 960}, Payload: []byte("mic")})
					}
				}
			}()
			require.Eventually(t, func() bool { return mics.Load() > 5 }, 10*time.Second, 20*time.Millisecond, "the microphone never arrived")
			require.Eventually(t, func() bool { up, _ := last(); return up }, 5*time.Second, 20*time.Millisecond, "the link was not reported up")

			network.cut.Store(true)
			require.Eventually(t, func() bool { up, n := last(); return n > 1 && !up }, 10*time.Second, 20*time.Millisecond, "the loss was not reported")
			require.Eventually(t, func() bool { return b.peerConnection.ICEConnectionState() == tc.until }, 10*time.Second, 20*time.Millisecond)
			network.cut.Store(false)

			started := time.Now()
			// restart does what the window does with a restart offer
			restart := func() string {
				again, err := b.RestartOffer()
				require.NoError(t, err)
				require.NoError(t, ui.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: again}))
				reply, err := ui.pc.CreateAnswer(nil)
				require.NoError(t, err)
				gathered := webrtc.GatheringCompletePromise(ui.pc)
				require.NoError(t, ui.pc.SetLocalDescription(reply))
				<-gathered
				require.NoError(t, b.SetRemoteAnswer(ui.pc.LocalDescription().SDP))
				return again
			}
			again := restart()

			// every line is still there, the whisper with its own parameters
			require.Equal(t, strings.Count(offer, "\nm="), strings.Count(again, "\nm="))
			require.Equal(t, strings.Count(offer, "a=mid:"), strings.Count(again, "a=mid:"))
			require.Contains(t, again, whisperFmtp)

			before := mics.Load()
			require.Eventually(t, func() bool { up, _ := last(); return up && mics.Load() > before+5 },
				3*time.Second, 20*time.Millisecond, "the microphone did not come back")
			require.Less(t, time.Since(started), 3*time.Second)

			// and the other way: a voice of the room is heard again on its track
			var seq uint16
			require.Eventually(t, func() bool {
				seq++
				_ = b.PushRemoteAudio(&media.MediaPacket{Broadcaster: peer(9), StreamID: "voice",
					Payload: rtpUnit(t, 0x9, seq, 960*uint32(seq), "voice")})
				return len(ui.packets("efslot-a0")) > 0
			}, 3*time.Second, 20*time.Millisecond, "the voices did not come back")

			// A second loss is restarted the same way, even when an offer in between never got its
			// answer, and the whisper line still carries.
			_, err = b.RestartOffer()
			require.NoError(t, err)
			restart()
			before = mics.Load()
			var wseq uint16
			require.Eventually(t, func() bool {
				wseq++
				_ = ui.whisper.WriteRTP(&rtp.Packet{Header: rtp.Header{Version: 2, SequenceNumber: wseq,
					Timestamp: uint32(wseq) * 960}, Payload: []byte("psst")})
				return mics.Load() > before+5 && whispers.Load() > 0
			}, 3*time.Second, 20*time.Millisecond, "the second restart lost the microphone or the whisper")
		})
	}
}
