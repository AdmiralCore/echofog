package media

import (
	"encoding/binary"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// frames sends n frames of perFrame units each, rtp packets of size bytes, from seq 1 on.
func rsFrames(t *testing.T, b *MediaDispatcher, n, perFrame, size int) (sent [][]byte) {
	t.Helper()
	seq := uint16(0)
	for f := range n {
		for u := range perFrame {
			seq++
			p := rtpH264(seq, u == perFrame-1, 1, size)
			binary.BigEndian.PutUint32(p[4:8], uint32(1+f)*1500)
			require.NoError(t, b.BroadcastLocalVideo("s1", p))
			sent = append(sent, p)
		}
	}
	return sent
}

type wireFrag struct {
	data []byte
	p    *MediaPacket
}

// sentTo waits for what s sent a peer to reach n packets and decodes them.
func sentTo(t *testing.T, s *mockSender, to types.PeerID, n int) (video, parity []wireFrag) {
	t.Helper()
	require.Eventually(t, func() bool { return len(s.to(to)) >= n }, time.Second, 5*time.Millisecond)
	time.Sleep(20 * time.Millisecond)
	for _, f := range s.to(to) {
		p, err := Decode(f.data)
		require.NoError(t, err)
		if p.Kind == FrameVideo {
			video = append(video, wireFrag{f.data, p})
		} else {
			parity = append(parity, wireFrag{f.data, p})
		}
	}
	return video, parity
}

// deliver gives d the packets from one peer, the video first, without the video at the places in lost.
func deliver(t *testing.T, d *MediaDispatcher, from types.PeerID, video, parity []wireFrag, lost ...int) {
	t.Helper()
	gone := map[int]bool{}
	for _, i := range lost {
		gone[i] = true
	}
	for i, f := range video {
		if !gone[i] {
			require.NoError(t, d.ProcessIncomingVideo(f.data, from))
		}
	}
	for _, f := range parity {
		require.NoError(t, d.ProcessIncomingVideo(f.data, from))
	}
}

// A stream goes out with a Reed-Solomon parity a frame, and a viewer repairs what a frame lost, a unit of one fragment
// or one fragment of a larger unit, without asking anybody.
func TestRSWireRepairsAViewer(t *testing.T) {
	for _, size := range []int{600, 1800} { // one fragment a unit, two
		b, v, bs, consumer, viewer := fecPair(t)
		var nacks atomic.Int32
		v.OnVideoNack = func(string, []NackEntry) { nacks.Add(1) }
		sent := rsFrames(t, b, 4, 5, size)
		frags := len(sent) * (size/1000 + 1)
		video, parity := sentTo(t, bs, viewer, frags+4)
		require.Len(t, video, frags)
		require.Len(t, parity, 4, "one a frame at a tenth")
		for _, q := range parity {
			assert.Equal(t, FrameVideoRS, q.p.Kind)
		}
		assert.Equal(t, uint64(4), b.StreamStats()["s1"].ParitySent)
		deliver(t, v, pid(1), video, parity, 1, len(video)/2+1)
		_, n := consumer.counts()
		require.Equal(t, len(sent), n, "size %d", size)
		assert.Equal(t, uint64(2), v.Stats().Recovered)
		fb := v.StreamFeedback(FeedbackInterval)["s1"]
		assert.Positive(t, fb.FirstLoss, "size %d: rebuilt units did not come the first time", size)
		assert.Zero(t, fb.Loss, "and nobody asked for them")
		time.Sleep(nackDelay + 30*time.Millisecond)
		assert.Zero(t, nacks.Load())
	}
}

// A relay passes the parity on as it came and repairs for itself, giving its child the repaired unit; the child repairs
// what its own link lost from the same parity.
func TestRSWireThroughARelay(t *testing.T) {
	kid := pid(3)
	b, r, bs, rs, rc, key := layerTree(t, kid)
	r.SetStreamWatching("s1", true)
	sent := rsFrames(t, b, 4, 5, 600)
	video, parity := sentTo(t, bs, pid(2), len(sent)+4)
	deliver(t, r, pid(1), video, parity, 2)
	_, n := rc.counts()
	require.Equal(t, len(sent), n, "the relay has every unit")
	kv, kp := sentTo(t, rs, kid, len(sent)+4)
	require.Len(t, kv, len(sent), "the repaired unit goes on")
	require.Len(t, kp, 4)
	for i := range kp {
		assert.Equal(t, parity[i].data, kp[i].data, "as it came")
	}

	ve := tree.NewStreamTreeEngine()
	ve.ApplyManifest(&tree.StreamManifest{StreamID: "s1", Broadcaster: pid(1), Epoch: 2, Subscribers: []types.PeerID{pid(2), kid},
		ParentMap: map[types.PeerID]types.PeerID{pid(2): pid(1), kid: pid(2)}, DistributionTree: map[types.PeerID][]types.PeerID{pid(1): {pid(2)}, pid(2): {kid}}})
	vc := &mockConsumer{}
	v := NewMediaDispatcher(kid, &mockSender{}, vc, ve)
	defer v.Close()
	require.NoError(t, v.SetRoomKey(key))
	v.SetStreamWatching("s1", true)
	deliver(t, v, pid(2), kv, kp, 7)
	_, n = vc.counts()
	assert.Equal(t, len(sent), n)
	assert.Equal(t, uint64(1), v.Stats().Recovered)
}

// A parity is taken only from the stream's feeder, and only in the name of the stream's broadcaster.
func TestRSWireParityOfStrangers(t *testing.T) {
	kid := pid(3)
	b, r, bs, rs, rc, _ := layerTree(t, kid)
	r.SetStreamWatching("s1", true)
	sent := rsFrames(t, b, 1, 5, 600)
	video, parity := sentTo(t, bs, pid(2), len(sent)+1)
	require.Len(t, parity, 1)
	forged := *parity[0].p
	forged.Payload = append([]byte(nil), forged.Payload...)
	forged.Payload[len(forged.Payload)-1] ^= 0xff
	named := *parity[0].p
	named.Broadcaster = pid(5)
	require.NoError(t, r.ProcessIncomingVideo(forged.Encode(), pid(9)))
	require.NoError(t, r.ProcessIncomingVideo(named.Encode(), pid(1)))
	deliver(t, r, pid(1), video, parity, 3)
	_, n := rc.counts()
	assert.Equal(t, len(sent), n, "the feeder's parity repairs")
	_, kp := sentTo(t, rs, kid, len(sent)+1)
	require.Len(t, kp, 1, "neither of the strangers' went on")
	assert.Equal(t, parity[0].data, kp[0].data)
}

// The old XOR parity is no longer read.
func TestRSWireDropsTheOldParity(t *testing.T) {
	_, v, _, _, _ := fecPair(t)
	old := (&MediaPacket{Kind: 0x06, Seq: 1, Broadcaster: pid(1), StreamID: "s1", FragCount: 4, Payload: make([]byte, 40)}).Encode()
	before := v.Stats().Malformed
	_ = v.ProcessIncomingVideo(old, pid(1))
	assert.Equal(t, before+1, v.Stats().Malformed)
}

// first_loss is the share of units that did not come the first time: those parity rebuilt and those asked for again,
// each once. Loss stays what was asked for.
func TestRSWireCountsTheFirstLoss(t *testing.T) {
	b, v, bs, _, viewer := fecPair(t)
	var mu sync.Mutex
	asked := 0
	v.OnVideoNack = func(_ string, lost []NackEntry) { mu.Lock(); asked += len(lost); mu.Unlock() }
	sent := rsFrames(t, b, 20, 5, 600)
	video, parity := sentTo(t, bs, viewer, len(sent)+20)
	require.Len(t, parity, 20)
	// frames 2 and 3 lose a unit each, which the parity rebuilds at once; frame 5 loses two, which are asked for
	lost := map[int]bool{6: true, 11: true, 21: true, 22: true}
	for f := range 20 {
		for i := 5 * f; i < 5*f+5; i++ {
			if !lost[i] {
				require.NoError(t, v.ProcessIncomingVideo(video[i].data, pid(1)))
			}
		}
		require.NoError(t, v.ProcessIncomingVideo(parity[f].data, pid(1)))
	}
	require.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return asked >= 2 }, time.Second, 5*time.Millisecond)
	require.NoError(t, v.ProcessIncomingVideo(video[21].data, pid(1))) // one comes again, parity rebuilds the other
	assert.Equal(t, uint64(3), v.Stats().Recovered)
	fb := v.StreamFeedback(FeedbackInterval)["s1"]
	require.Positive(t, fb.Loss)
	assert.InDelta(t, 2*fb.Loss, fb.FirstLoss, 1e-9, "four units not there at first, two of them asked for: %+v", fb)
}

// A fragment of a unit not whole yet is not authenticated: it counts for a block only in the name of the stream's
// broadcaster.
func TestRSWireUnfinishedFragmentsInAnotherName(t *testing.T) {
	b, v, bs, _, viewer := fecPair(t)
	sent := rsFrames(t, b, 1, 1, 1800)
	video, _ := sentTo(t, bs, viewer, 2*len(sent)+1)
	require.Len(t, video, 2)
	named := *video[0].p
	named.Broadcaster = pid(5)
	require.NoError(t, v.ProcessIncomingVideo(named.Encode(), pid(1)))
	require.NoError(t, v.ProcessIncomingVideo(video[0].data, pid(1)))

	v.fecRx.mu.Lock()
	defer v.fecRx.mu.Unlock()
	assert.Contains(t, v.fecRx.streams, sourceKey{FrameVideo, pid(1), "s1"}, "the broadcaster's own is kept")
	assert.NotContains(t, v.fecRx.streams, sourceKey{FrameVideo, pid(5), "s1"})
}
