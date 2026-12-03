package media

import (
	"encoding/binary"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// blockedSender blocks every unreliable send until released, and then records how old each packet was
// when it went out (the first 8 bytes of a payload are the time it was queued).
type blockedSender struct {
	release chan struct{}
	mu      sync.Mutex
	video   []time.Duration
	audio   int
	tid     []byte
}

func (b *blockedSender) SendRawFrame(types.PeerID, transport.Kind, []byte) error { return nil }

func (b *blockedSender) SendUnreliableFrame(_ types.PeerID, k transport.Kind, p []byte) error {
	<-b.release
	age := time.Since(time.Unix(0, int64(binary.BigEndian.Uint64(p))))
	b.mu.Lock()
	defer b.mu.Unlock()
	if k == transport.MediaAudio {
		b.audio++
		return nil
	}
	b.video = append(b.video, age)
	b.tid = append(b.tid, p[8])
	return nil
}

func stamped(tid byte) []byte {
	p := make([]byte, 1200)
	binary.BigEndian.PutUint64(p, uint64(time.Now().UnixNano()))
	p[8] = tid
	return p
}

// Video of 12 Mbit/s (30 frames a second of 42 packets; the base layer every fourth frame, T1 on the
// frames between, T2 on the odd ones) and audio every 20 ms, while the sender blocks for 2 s: when it
// is free again the first packet it hears is not seconds old, no audio is lost, the base layer is whole
// or the viewer's video was flushed once and the encoder asked for a keyframe.
func TestBlockedSenderDoesNotServeOldVideo(t *testing.T) {
	snd := &blockedSender{release: make(chan struct{})}
	o := NewOutbox(snd)
	defer o.Close()
	var flushed atomic.Int32
	o.SetFlushHandler(func(types.PeerID) { flushed.Add(1) })
	peer := types.PeerID{1}

	var audioSent, baseSent int
	produce := func(d time.Duration) {
		end := time.Now().Add(d)
		for i := 0; time.Now().Before(end); i++ {
			tid := []VideoClass{VideoT0, VideoT2, VideoT1, VideoT2}[i%4]
			for j := 0; j < 42; j++ {
				o.SendVideo(peer, tid, uint64(i)+1, transport.MediaVideo, stamped(byte(tid)))
				if tid == VideoT0 {
					baseSent++
				}
			}
			for k := 0; k < 2; k++ { // audio every 16-17 ms
				if o.Send(peer, ClassAudio, transport.MediaAudio, stamped(0)) {
					audioSent++
				}
			}
			time.Sleep(33 * time.Millisecond)
		}
	}
	produce(2 * time.Second)
	require.Greater(t, o.VideoQueueDelay(), 500*time.Millisecond, "a queue that waited two seconds says so")
	close(snd.release)
	produce(400 * time.Millisecond)
	time.Sleep(200 * time.Millisecond)

	snd.mu.Lock()
	defer snd.mu.Unlock()
	require.Greater(t, len(snd.video), 3)
	// video[0] is the packet that was already in flight when the sender blocked
	require.LessOrEqual(t, snd.video[1], 300*time.Millisecond, "first video packet after the block is old: %v", snd.video[1])
	require.Equal(t, audioSent, snd.audio, "audio lost")
	st := o.Stats()
	require.Positive(t, st.AgedT2+st.AgedT1, "old upper layers are cut by age")
	require.Positive(t, st.AgedT2+st.Dropped[ClassVideo], "upper layers are what goes")
	if st.Flushes == 0 {
		var base int
		for _, tid := range snd.tid {
			if tid == byte(VideoT0) {
				base++
			}
		}
		require.Equal(t, baseSent, base, "base layer must be whole unless the queue was flushed")
	} else {
		require.Equal(t, int32(st.Flushes), flushed.Load(), "a flush asks for a keyframe")
	}
}
