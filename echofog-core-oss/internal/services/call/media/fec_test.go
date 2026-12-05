package media

import (
	"encoding/binary"
	"math/rand"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rtpH264 builds an H.264 RTP packet of size bytes whose payload is an FU-A fragment of a NAL
// unit of type nal.
func rtpH264(seq uint16, marker bool, nal byte, size int) []byte {
	b := make([]byte, size)
	b[0] = 0x80
	b[1] = 96
	if marker {
		b[1] |= 0x80
	}
	binary.BigEndian.PutUint16(b[2:4], seq)
	b[12] = 0x60 | 28 // FU-A indicator
	b[13] = nal
	for i := 14; i < size; i++ {
		b[i] = byte(seq) ^ byte(i)
	}
	return b
}

func TestRTPKeyframeDetection(t *testing.T) {
	assert.True(t, rtpKeyframe(rtpH264(1, false, 5, 100)), "FU-A of an IDR slice")
	assert.False(t, rtpKeyframe(rtpH264(1, false, 1, 100)), "FU-A of an ordinary slice")
	assert.True(t, rtpKeyframeEnd(rtpH264(1, true, 5, 100)))
	assert.False(t, rtpKeyframeEnd(rtpH264(1, false, 5, 100)))

	single := []byte{0x80, 96, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0x65, 1, 2}
	assert.True(t, rtpKeyframe(single), "single NAL unit, IDR")
	single[12] = 0x41
	assert.False(t, rtpKeyframe(single))

	stap := []byte{0x80, 96, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0x78, 0, 2, 0x67, 9, 0, 2, 0x68, 9}
	assert.True(t, rtpKeyframe(stap), "STAP-A with SPS and PPS")

	ext := []byte{0x90, 96, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0xbe, 0xde, 0, 1, 1, 2, 3, 4, 0x65, 1}
	assert.True(t, rtpKeyframe(ext), "past a header extension")
	assert.False(t, rtpKeyframe([]byte{1, 2, 3}))
}

// sealedUnits seals n two-fragment units of one stream, of NAL type nal, starting at seq first.
func sealedUnits(t *testing.T, key []byte, bcast types.PeerID, first uint32, n int, nal byte) (wire [][]byte, rtp [][]byte) {
	for seq := first; seq < first+uint32(n); seq++ {
		r := rtpH264(uint16(seq), false, nal, 1800)
		frags, err := sealUnit(&MediaPacket{Kind: FrameVideo, Seq: seq, Broadcaster: bcast, StreamID: "s1", Payload: r}, key, fecReserve)
		require.NoError(t, err)
		require.Len(t, frags, 2)
		wire = append(wire, frags...)
		rtp = append(rtp, r)
	}
	return wire, rtp
}

// fecPair is a broadcaster and one viewer of its stream.
func fecPair(t *testing.T) (b, v *MediaDispatcher, bs *mockSender, consumer *mockConsumer, viewer types.PeerID) {
	bcast, viewer := pid(1), pid(2)
	key := newKey(t)
	manifest := &tree.StreamManifest{
		StreamID: "s1", Broadcaster: bcast, Epoch: 2, Subscribers: []types.PeerID{viewer},
		ParentMap:        map[types.PeerID]types.PeerID{viewer: bcast},
		DistributionTree: map[types.PeerID][]types.PeerID{bcast: {viewer}},
	}
	be, ve := tree.NewStreamTreeEngine(), tree.NewStreamTreeEngine()
	be.ApplyManifest(manifest)
	ve.ApplyManifest(manifest)
	bs = &mockSender{}
	b = NewMediaDispatcher(bcast, bs, nil, be)
	consumer = &mockConsumer{}
	v = NewMediaDispatcher(viewer, &mockSender{}, consumer, ve)
	require.NoError(t, b.SetRoomKey(key))
	require.NoError(t, v.SetRoomKey(key))
	v.SetStreamWatching("s1", true)
	t.Cleanup(func() { b.Close(); v.Close() })
	return b, v, bs, consumer, viewer
}

func TestWantKeyframeWaitsForTheAnswer(t *testing.T) {
	b, v, bs, _, viewer := fecPair(t)
	assert.True(t, v.WantKeyframe("s1"))
	assert.False(t, v.WantKeyframe("s1"), "one is on its way")
	assert.True(t, v.WantKeyframe("other"), "streams are apart")

	require.NoError(t, b.BroadcastLocalVideo("s1", rtpH264(1, false, 5, 1800)))
	require.NoError(t, b.BroadcastLocalVideo("s1", rtpH264(2, true, 5, 1800)))
	require.Eventually(t, func() bool { return len(bs.to(viewer)) >= 4 }, time.Second, 5*time.Millisecond)
	for _, f := range bs.to(viewer) {
		require.NoError(t, v.ProcessIncomingVideo(f.data, pid(1)))
	}
	assert.True(t, v.WantKeyframe("s1"), "the keyframe came")

	v.mu.Lock()
	v.keyWanted["s1"] = time.Now().Add(-KeyframePending)
	v.mu.Unlock()
	assert.True(t, v.WantKeyframe("s1"), "a request that went unanswered is repeated")
}

func TestLossTimingFollowsTheRoundTrip(t *testing.T) {
	d := NewMediaDispatcher(pid(1), nil, nil, nil)
	defer d.Close()
	d.mu.Lock()
	defer d.mu.Unlock()
	wait, retry := d.lossTimingLocked("s")
	assert.Equal(t, reorderWindow, wait)
	assert.Equal(t, nackRetry, retry)

	d.sampleRTTLocked("s", 20*time.Millisecond)
	wait, retry = d.lossTimingLocked("s")
	assert.Equal(t, reorderWindow, wait, "a short path keeps the old window")
	assert.Equal(t, nackRetry, retry)

	d.rtt["s"] = 0
	for i := 0; i < 60; i++ {
		d.sampleRTTLocked("s", 300*time.Millisecond)
	}
	wait, retry = d.lossTimingLocked("s")
	assert.InDelta(t, float64(680*time.Millisecond), float64(wait), float64(5*time.Millisecond))
	assert.InDelta(t, float64(390*time.Millisecond), float64(retry), float64(5*time.Millisecond))

	d.sampleRTTLocked("s", 10*time.Second)
	wait, retry = d.lossTimingLocked("s")
	assert.Equal(t, maxLossWait, wait)
	assert.Equal(t, maxNackRetry, retry)
}

// On a path that loses 2% of packets at random, a unit of two fragments is lost about 4% of the
// time without repair. Parity alone, with no NACK at all, brings most of them back; what is left
// is blocks that lost more packets than they had parities, which NACKs then fetch.
func TestFECOnALossyPath(t *testing.T) {
	b, v, bs, consumer, viewer := fecPair(t)
	const units = 600
	for seq := uint16(1); seq <= units; seq++ {
		require.NoError(t, b.BroadcastLocalVideo("s1", rtpH264(seq, seq%8 == 0, 1, 1800)))
	}
	time.Sleep(2 * fecGroupAge)
	require.Eventually(t, func() bool { return len(bs.to(viewer)) >= 2*units+units/5 }, 2*time.Second, 5*time.Millisecond)

	rng := rand.New(rand.NewSource(7))
	dropped := 0
	for _, f := range bs.to(viewer) {
		if rng.Intn(100) < 2 {
			dropped++
			continue
		}
		require.NoError(t, v.ProcessIncomingVideo(f.data, pid(1)))
	}
	_, n := consumer.counts()
	t.Logf("dropped %d packets, %d of %d units played, %d fragments rebuilt", dropped, n, units, v.Stats().Recovered)
	assert.Greater(t, dropped, 10)
	assert.LessOrEqual(t, units-n, dropped/3, "without parity nearly every dropped packet costs a unit")
}

// Real paths lose packets in runs. A frame of eight units here is sixteen fragments with two
// parities: runs of one or two packets starting at 1% of packets are rebuilt, except where two
// fall into the same block.
func TestFECOnABurstyPath(t *testing.T) {
	b, v, bs, consumer, viewer := fecPair(t)
	const units = 600
	for seq := uint16(1); seq <= units; seq++ {
		require.NoError(t, b.BroadcastLocalVideo("s1", rtpH264(seq, seq%8 == 0, 1, 1800)))
	}
	time.Sleep(3 * fecGroupAge)
	require.Eventually(t, func() bool { return len(bs.to(viewer)) >= 2*units+units/5 }, 2*time.Second, 5*time.Millisecond)

	rng := rand.New(rand.NewSource(11))
	dropped, run := 0, 0
	for _, f := range bs.to(viewer) {
		if run == 0 && rng.Intn(100) == 0 {
			run = 1 + rng.Intn(2)
		}
		if run > 0 {
			run--
			dropped++
			continue
		}
		require.NoError(t, v.ProcessIncomingVideo(f.data, pid(1)))
	}
	_, n := consumer.counts()
	t.Logf("dropped %d packets in runs, %d of %d units played, %d fragments rebuilt", dropped, n, units, v.Stats().Recovered)
	assert.Greater(t, dropped, 15)
	assert.GreaterOrEqual(t, n, units*98/100, "runs no longer than the parities of a block are rebuilt")
}

// A parity cannot be authenticated, so only the stream's feeder's is taken. One that another
// member sent first is neither relayed nor kept, and does not shadow the real one.
func TestFECParityOnlyFromTheFeeder(t *testing.T) {
	kid := pid(3)
	b, r, bs, rs, _, _ := layerTree(t, kid)
	for seq := uint16(1); seq <= 20; seq++ {
		require.NoError(t, b.BroadcastLocalVideo("s1", rtpH264(seq, seq%5 == 0, 1, 1800)))
	}
	var real []byte
	require.Eventually(t, func() bool {
		for _, f := range bs.to(pid(2)) {
			if p, _ := Decode(f.data); p.Kind == FrameVideoRS {
				real = f.data
				return true
			}
		}
		return false
	}, time.Second, 5*time.Millisecond, "the broadcaster sends parities")
	p, err := Decode(real)
	require.NoError(t, err)
	forged := *p
	forged.Payload = append([]byte(nil), p.Payload...)
	forged.Payload[len(forged.Payload)-1] ^= 0xff
	require.NoError(t, r.ProcessIncomingVideo(forged.Encode(), pid(9)))
	require.NoError(t, r.ProcessIncomingVideo(real, pid(1)))
	var relayed [][]byte
	parities := func() [][]byte {
		var out [][]byte
		for _, f := range rs.to(kid) {
			if q, _ := Decode(f.data); q.Kind == FrameVideoRS {
				out = append(out, f.data)
			}
		}
		return out
	}
	require.Eventually(t, func() bool { return len(parities()) > 0 }, time.Second, 5*time.Millisecond)
	time.Sleep(30 * time.Millisecond) // a second one would be on its way by now
	relayed = parities()
	require.Len(t, relayed, 1, "one parity went on")
	assert.Equal(t, real, relayed[0], "and it is the feeder's")
}

// A wrong parity from the feeder rebuilds garbage: the unit it completes does not open. The unit
// is not lost for it: it keeps the fragment that came, and the real one completes it.
func TestFECWrongParityDoesNotCostTheUnit(t *testing.T) {
	_, v, _, consumer, _ := fecPair(t)
	key := newKey(t)
	require.NoError(t, v.SetRoomKey(key))
	wire, rtp := sealedUnits(t, key, pid(1), 5, 2, 1) // units 5 and 6, two fragments each
	u1, err := Decode(wire[3])
	require.NoError(t, err)
	fake := *u1
	fake.Payload = make([]byte, len(u1.Payload))
	for i := range fake.Payload {
		fake.Payload[i] = byte(i*7 + 1)
	}
	// the parity of units 5 and 6, made over a second fragment of unit 6 that is not the one sent
	s := newRSSender()
	now := time.Now()
	out := s.add("s1", 5, wire[:2], rtp[0], rsShare, now)
	out = append(out, s.add("s1", 6, [][]byte{wire[2], fake.Encode()}, rtp[1], rsShare, now)...)
	out = append(out, s.flush(rsShare, now.Add(fecGroupAge+time.Millisecond))...)
	require.Len(t, out, 1)
	parity := (&MediaPacket{Kind: FrameVideoRS, Seq: out[0].first, Broadcaster: pid(1), StreamID: "s1", FragIdx: out[0].j, FragCount: out[0].m, Payload: out[0].payload}).Encode()

	require.NoError(t, v.ProcessIncomingVideo(parity, pid(1)))
	require.NoError(t, v.ProcessIncomingVideo(wire[2], pid(1))) // unit 6 waits for its second fragment
	require.NoError(t, v.ProcessIncomingVideo(wire[0], pid(1)))
	require.NoError(t, v.ProcessIncomingVideo(wire[1], pid(1))) // unit 5 plays; the parity rebuilds a fake one for 6
	assert.Equal(t, uint64(1), v.Stats().Recovered)
	_, got := consumer.counts()
	require.Equal(t, 1, got, "the fake fragment does not open unit 6")
	require.NoError(t, v.ProcessIncomingVideo(wire[3], pid(1)))
	_, got = consumer.counts()
	require.Equal(t, 2, got, "the real fragment completes unit 6")
	consumer.mu.Lock()
	defer consumer.mu.Unlock()
	assert.Equal(t, rtp[1], consumer.videoPackets[1].Payload)
}
