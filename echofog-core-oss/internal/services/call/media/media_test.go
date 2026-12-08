package media

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type sentFrame struct {
	peer     types.PeerID
	kind     transport.Kind
	data     []byte
	reliable bool
}

type mockSender struct {
	mu      sync.Mutex
	sent    []sentFrame
	block   map[types.PeerID]chan struct{} // peers whose sends hang until the channel closes
	tooBig  bool
	failFor map[types.PeerID]bool
}

func (m *mockSender) record(peer types.PeerID, kind transport.Kind, data []byte, reliable bool) error {
	m.mu.Lock()
	gate := m.block[peer]
	fail := m.failFor[peer]
	m.mu.Unlock()
	if gate != nil {
		<-gate
	}
	if fail {
		return errors.New("peer not connected")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, sentFrame{peer, kind, data, reliable})
	return nil
}

func (m *mockSender) SendRawFrame(peerID types.PeerID, msgType transport.Kind, payload []byte) error {
	return m.record(peerID, msgType, payload, true)
}

func (m *mockSender) SendUnreliableFrame(peerID types.PeerID, msgType transport.Kind, payload []byte) error {
	if m.tooBig {
		return transport.ErrDatagramTooLarge
	}
	return m.record(peerID, msgType, payload, false)
}

func (m *mockSender) to(peer types.PeerID) []sentFrame {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []sentFrame
	for _, f := range m.sent {
		if f.peer == peer {
			out = append(out, f)
		}
	}
	return out
}

func (m *mockSender) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sent)
}

type mockConsumer struct {
	mu           sync.Mutex
	audioPackets []*MediaPacket
	videoPackets []*MediaPacket
}

func (m *mockConsumer) OnLocalAudio(packet *MediaPacket) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.audioPackets = append(m.audioPackets, packet)
}

func (m *mockConsumer) OnLocalVideo(packet *MediaPacket) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.videoPackets = append(m.videoPackets, packet)
}

func (m *mockConsumer) counts() (int, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.audioPackets), len(m.videoPackets)
}

func pid(b byte) types.PeerID {
	var id types.PeerID
	id[0] = b
	return id
}

func newKey(t testing.TB) []byte {
	k := make([]byte, 32)
	_, err := rand.Read(k)
	require.NoError(t, err)
	return k
}

func TestMediaPacket_SealOpenFragmentsAndAAD(t *testing.T) {
	key := newKey(t)
	payload := make([]byte, 3500) // 3 fragments
	_, _ = rand.Read(payload)

	unit := &MediaPacket{Kind: FrameVideo, Seq: 77, Timestamp: 123, Broadcaster: pid(1), StreamID: "screen-1", Payload: payload}
	frags, err := SealUnit(unit, key)
	require.NoError(t, err)
	require.Len(t, frags, 3)

	var ct []byte
	for i, raw := range frags {
		assert.LessOrEqual(t, len(raw), DatagramBudget)
		p, err := Decode(raw)
		require.NoError(t, err)
		assert.Equal(t, uint8(i), p.FragIdx)
		assert.Equal(t, uint8(3), p.FragCount)
		assert.Equal(t, unit.Broadcaster, p.Broadcaster)
		ct = append(ct, p.Payload...)
	}
	hdr, _ := Decode(frags[0])
	plain, err := OpenUnit(hdr, ct, key)
	require.NoError(t, err)
	assert.Equal(t, payload, plain)

	// A relay re-labelling the broadcaster, stream or seq breaks authentication.
	forged := *hdr
	forged.Broadcaster = pid(66)
	_, err = OpenUnit(&forged, ct, key)
	assert.ErrorIs(t, err, ErrDecryptionFailed)
	forged = *hdr
	forged.Seq++
	_, err = OpenUnit(&forged, ct, key)
	assert.ErrorIs(t, err, ErrDecryptionFailed)

	_, err = OpenUnit(hdr, ct, newKey(t))
	assert.ErrorIs(t, err, ErrDecryptionFailed)

	_, err = SealUnit(unit, []byte("short"))
	assert.ErrorIs(t, err, ErrBadKey)
	_, err = SealUnit(&MediaPacket{Kind: FrameVideo, StreamID: "s", Payload: make([]byte, MaxFragments*fragmentPayload(1))}, key)
	assert.ErrorIs(t, err, ErrUnitTooLarge)
}

func TestMediaPacket_UnitThatFitsTravelsAsOneDatagram(t *testing.T) {
	key := newKey(t)
	for _, id := range []string{"s", "screen-1", string(bytes.Repeat([]byte{'x'}, MaxStreamIDLen))} {
		fits := DatagramBudget - SealOverhead(len(id))
		one, err := SealUnit(&MediaPacket{Kind: FrameVideo, StreamID: id, Payload: make([]byte, fits)}, key)
		require.NoError(t, err)
		require.Len(t, one, 1, id)
		assert.Equal(t, DatagramBudget, len(one[0]), "a full unit uses the whole budget")

		two, err := SealUnit(&MediaPacket{Kind: FrameVideo, StreamID: id, Payload: make([]byte, fits+1)}, key)
		require.NoError(t, err)
		require.Len(t, two, 2, id)
		assert.InDelta(t, len(two[0]), len(two[1]), 1, "fragments are split evenly")
	}
	// a typical Chrome RTP packet with a short stream ID is a single datagram
	one, err := SealUnit(&MediaPacket{Kind: FrameVideo, StreamID: "screen-1", Payload: make([]byte, 1100)}, key)
	require.NoError(t, err)
	assert.Len(t, one, 1)
}

// A capture that sizes its RTP packets by VideoUnitBudget sends each as one datagram, room for
// FEC and the sender's signature included.
func TestMediaPacket_VideoUnitBudget(t *testing.T) {
	key := newKey(t)
	for _, id := range []string{"s", "screen_1730000000000", string(bytes.Repeat([]byte{'x'}, MaxStreamIDLen))} {
		fits := VideoUnitBudget(len(id)) + UnitSigLen // the sender's signature rides in the unit
		one, err := sealUnit(&MediaPacket{Kind: FrameVideo, StreamID: id, Payload: make([]byte, fits)}, key, fecReserve)
		require.NoError(t, err)
		assert.Len(t, one, 1, id)
		two, err := sealUnit(&MediaPacket{Kind: FrameVideo, StreamID: id, Payload: make([]byte, fits+1)}, key, fecReserve)
		require.NoError(t, err)
		assert.Len(t, two, 2, id)
	}
	assert.GreaterOrEqual(t, VideoUnitBudget(len("screen_1730000000000")), 1050)
}

// The v2 session carries 1232 bytes, not the 1243 of the v1 QUIC budget. A capture unit of
// VideoUnitBudgetFor travels as one datagram there; the v1 budget would make it two.
func TestVideoUnitBudgetForTheV2Floor(t *testing.T) {
	key := newKey(t)
	const floor = 1232
	for _, id := range []string{"s1", "screen_1730000000000", string(bytes.Repeat([]byte{'x'}, MaxStreamIDLen))} {
		reserve := fecReserve + (DatagramBudget - floor)
		budget := VideoUnitBudgetFor(len(id), floor)
		one, err := sealUnit(&MediaPacket{Kind: FrameVideo, StreamID: id, Payload: make([]byte, budget+UnitSigLen)}, key, reserve)
		require.NoError(t, err)
		assert.Len(t, one, 1, "%s: a unit of the v2 budget travels as one datagram", id)
		two, err := sealUnit(&MediaPacket{Kind: FrameVideo, StreamID: id, Payload: make([]byte, VideoUnitBudget(len(id))+UnitSigLen)}, key, reserve)
		require.NoError(t, err)
		assert.Len(t, two, 2, "%s: the v1 budget is too large for a v2 datagram and is split", id)
	}
	assert.Equal(t, VideoUnitBudget(8), VideoUnitBudgetFor(8, DatagramBudget), "the v1 floor keeps the v1 budget")
	assert.Equal(t, VideoUnitBudget(8), VideoUnitBudgetFor(8, 0))
}

func TestMediaPacket_DecodeRejectsMalformed(t *testing.T) {
	good := (&MediaPacket{Kind: FrameAudio, Seq: 1, StreamID: "voice", FragCount: 1, Payload: []byte("x")}).Encode()

	_, err := Decode(good[:10])
	assert.ErrorIs(t, err, ErrPacketTooShort)

	bad := append([]byte(nil), good...)
	bad[1] = 1
	_, err = Decode(bad)
	assert.ErrorIs(t, err, ErrBadPacketVersion)

	bad = append([]byte(nil), good...)
	bad[fixedHeaderLen+5+1] = 0 // frag count 0
	_, err = Decode(bad)
	assert.ErrorIs(t, err, ErrBadFragment)

	bad = append([]byte(nil), good...)
	bad[fixedHeaderLen+5] = 3 // idx >= count
	_, err = Decode(bad)
	assert.ErrorIs(t, err, ErrBadFragment)

	bad = append([]byte(nil), good...)
	bad[42] = 200 // stream id length beyond limit
	_, err = Decode(bad)
	assert.ErrorIs(t, err, ErrStreamIDTooLong)
}

func TestReplayWindow(t *testing.T) {
	var w replayWindow
	now := time.Now()
	assert.False(t, w.seen(100))
	assert.True(t, w.mark(100, now)) // the unit authenticated
	assert.True(t, w.seen(100), "duplicate")
	assert.False(t, w.mark(100, now), "a copy that came second")
	assert.False(t, w.seen(99), "late but inside window")
	assert.True(t, w.mark(99, now))
	assert.True(t, w.mark(2000, now))
	assert.True(t, w.seen(2000-replayWindowSize), "too old")
	assert.False(t, w.mark(2000-replayWindowSize, now))
	assert.True(t, w.mark(2000-replayWindowSize+1, now))

	// uint32 wrap-around
	var wrap replayWindow
	for _, s := range []uint32{^uint32(0) - 1, ^uint32(0), 0, 1} {
		assert.True(t, wrap.mark(s, now))
	}
	assert.True(t, wrap.seen(^uint32(0)))

	// parity, which cannot be authenticated alone, is told apart by its number in the block
	var fec replayWindow
	assert.True(t, fec.checkFragment(7, 0, now))
	assert.False(t, fec.checkFragment(7, 0, now))
	assert.True(t, fec.checkFragment(7, 1, now))
}

// Nothing that did not authenticate is remembered: neither a far-ahead number (which used to jump
// the window past the source) nor the very next one (which used to shadow the real unit).
func TestReplayWindowIgnoresUnauthenticatedUnits(t *testing.T) {
	now := time.Now()
	var w replayWindow
	for s := uint32(10); s < 20; s++ {
		require.True(t, w.mark(s, now))
	}
	assert.False(t, w.seen(20+1<<31-1), "a forgery far ahead is merely looked at")
	assert.False(t, w.seen(20), "and so is one right ahead")
	for s := uint32(20); s < 30; s++ {
		assert.True(t, w.mark(s, now), "the real stream after the forgery: %d", s)
	}
	assert.True(t, w.seen(15), "still a duplicate")
}

func TestReassembler_OutOfOrderAndExpiry(t *testing.T) {
	key := newKey(t)
	payload := bytes.Repeat([]byte{7}, 2500)
	frags, err := SealUnit(&MediaPacket{Kind: FrameVideo, Seq: 5, Broadcaster: pid(1), StreamID: "s", Payload: payload}, key)
	require.NoError(t, err)
	require.Len(t, frags, 3)

	r := newReassembler()
	now := time.Now()
	for _, i := range []int{2, 0} {
		p, _ := Decode(frags[i])
		_, _, done := r.add(p, frags[i], now, false)
		assert.False(t, done)
	}
	p, _ := Decode(frags[1])
	ct, raws, done := r.add(p, frags[1], now, false)
	require.True(t, done)
	assert.Equal(t, frags, raws, "the wire fragments, in order, to relay")
	plain, err := OpenUnit(p, ct, key)
	require.NoError(t, err)
	assert.Equal(t, payload, plain)

	p, _ = Decode(frags[0])
	_, _, done = r.add(p, frags[0], now, false)
	assert.False(t, done)
	assert.Equal(t, 0, r.expire(now.Add(reassemblyTimeout/2)))
	assert.Equal(t, 1, r.expire(now.Add(reassemblyTimeout)))
}

func TestMediaDispatcher_VoiceFloodAndDelivery(t *testing.T) {
	coord, relay, leaf, other := pid(1), pid(2), pid(3), pid(4)
	key := newKey(t)
	sender := &mockSender{}
	consumer := &mockConsumer{}
	d := NewMediaDispatcher(relay, sender, consumer, tree.NewStreamTreeEngine())
	defer d.Close()
	require.NoError(t, d.SetRoomKey(key))
	d.SetVoiceManifest(&tree.TreeManifest{
		Coordinator: coord,
		ParentMap:   map[types.PeerID]tree.ParentAssignment{relay: {PrimaryParent: coord, StandbyParent: other}, leaf: {PrimaryParent: relay}},
		ChildrenMap: map[types.PeerID][]types.PeerID{coord: {relay, other}, relay: {leaf}},
	})

	frags, err := SealUnit(&MediaPacket{Kind: FrameAudio, Seq: 1, Broadcaster: coord, StreamID: "voice", Payload: []byte("opus-from-coord")}, key)
	require.NoError(t, err)
	require.NoError(t, d.ProcessIncomingAudio(frags[0], coord))
	require.NoError(t, d.ProcessIncomingAudio(frags[0], coord)) // duplicate

	assert.Eventually(t, func() bool { return len(sender.to(leaf)) == 1 }, time.Second, 5*time.Millisecond)
	assert.Empty(t, sender.to(coord), "never echo back to the sender")
	a, _ := consumer.counts()
	assert.Equal(t, 1, a)
	assert.Equal(t, []byte("opus-from-coord"), consumer.audioPackets[0].Payload)
	assert.Equal(t, uint64(1), d.Stats().Duplicates)
	assert.False(t, sender.to(leaf)[0].reliable, "media must use datagrams")

	// Audio from the leaf goes up to the coordinator.
	frags, _ = SealUnit(&MediaPacket{Kind: FrameAudio, Seq: 9, Broadcaster: leaf, StreamID: "voice", Payload: []byte("up")}, key)
	require.NoError(t, d.ProcessIncomingAudio(frags[0], leaf))
	assert.Eventually(t, func() bool { return len(sender.to(coord)) == 1 }, time.Second, 5*time.Millisecond)

	// Standby failover: upstream switches, an adopted orphan gets fed too.
	d.UseStandbyParent(other)
	orphan := pid(9)
	d.Adopt(orphan)
	require.NoError(t, d.BroadcastLocalAudio([]byte("mine")))
	assert.Eventually(t, func() bool {
		return len(sender.to(other)) == 1 && len(sender.to(orphan)) == 1 && len(sender.to(leaf)) == 2
	}, time.Second, 5*time.Millisecond)
	assert.Len(t, sender.to(coord), 1, "dead primary parent is bypassed")
}

func TestMediaDispatcher_RejectsTamperedAndPlaintext(t *testing.T) {
	self, peer := pid(2), pid(1)
	consumer := &mockConsumer{}
	sender := &mockSender{}
	d := NewMediaDispatcher(self, sender, consumer, tree.NewStreamTreeEngine())
	defer d.Close()

	// Without a key nothing is sent: no silent plaintext fallback.
	assert.ErrorIs(t, d.BroadcastLocalAudio([]byte("secret")), ErrBadKey)
	assert.ErrorIs(t, d.SetRoomKey([]byte("short")), ErrBadKey)
	require.NoError(t, d.SetRoomKey(newKey(t)))

	// Ciphertext under another key is dropped, never played as noise.
	frags, _ := SealUnit(&MediaPacket{Kind: FrameAudio, Seq: 1, Broadcaster: peer, StreamID: "voice", Payload: []byte("x")}, newKey(t))
	require.NoError(t, d.ProcessIncomingAudio(frags[0], peer))
	a, _ := consumer.counts()
	assert.Equal(t, 0, a)
	assert.Equal(t, uint64(1), d.Stats().DecryptFailures)

	// Garbage is rejected.
	assert.Error(t, d.ProcessIncomingVideo([]byte{1, 2, 3}, peer))
	assert.Equal(t, uint64(1), d.Stats().Malformed)
}

func TestMediaDispatcher_VideoTreeWatchingAndLoss(t *testing.T) {
	bcast, self, child := pid(1), pid(2), pid(3)
	key := newKey(t)
	engine := tree.NewStreamTreeEngine()
	engine.ApplyManifest(&tree.StreamManifest{
		StreamID: "s1", Broadcaster: bcast, Epoch: 2, Subscribers: []types.PeerID{self, child},
		ParentMap:        map[types.PeerID]types.PeerID{self: bcast, child: self},
		DistributionTree: map[types.PeerID][]types.PeerID{bcast: {self}, self: {child}},
	})
	sender := &mockSender{}
	consumer := &mockConsumer{}
	d := NewMediaDispatcher(self, sender, consumer, engine)
	defer d.Close()
	require.NoError(t, d.SetRoomKey(key))

	var losses atomic.Int32
	d.OnVideoLoss = func(string, types.PeerID) { losses.Add(1) }

	send := func(seq uint32) {
		frags, err := SealUnit(&MediaPacket{Kind: FrameVideo, Seq: seq, Broadcaster: bcast, StreamID: "s1", Payload: bytes.Repeat([]byte{byte(seq)}, 1800)}, key)
		require.NoError(t, err)
		for _, f := range frags {
			require.NoError(t, d.ProcessIncomingVideo(f, bcast))
		}
	}

	send(1) // relay only: not watching
	_, v := consumer.counts()
	assert.Equal(t, 0, v)
	assert.Eventually(t, func() bool { return len(sender.to(child)) == 2 }, time.Second, 5*time.Millisecond)

	d.SetStreamWatching("s1", true)
	send(2)
	send(4) // seq 3 lost
	_, v = consumer.counts()
	assert.Equal(t, 2, v)
	assert.Equal(t, int32(0), losses.Load(), "a gap waits out the reorder window")
	assert.Eventually(t, func() bool { return losses.Load() == 1 }, time.Second, 5*time.Millisecond)

	// merely reordered units are not loss
	send(5)
	send(7)
	send(6)
	time.Sleep(reorderWindow + 100*time.Millisecond)
	assert.Equal(t, int32(1), losses.Load())
	assert.Equal(t, bytes.Repeat([]byte{2}, 1800), consumer.videoPackets[0].Payload)
}

// A fragment lost between a relay and its child comes back from the relay's ring after a NACK,
// so the child never asks the broadcaster for a keyframe.
func TestMediaDispatcher_NackRecoversLostFragment(t *testing.T) {
	bcast, relay, child, stranger := pid(1), pid(2), pid(3), pid(9)
	key := newKey(t)
	manifest := &tree.StreamManifest{
		StreamID: "s1", Broadcaster: bcast, Epoch: 2, Subscribers: []types.PeerID{relay, child},
		ParentMap:        map[types.PeerID]types.PeerID{relay: bcast, child: relay},
		DistributionTree: map[types.PeerID][]types.PeerID{bcast: {relay}, relay: {child}},
	}
	relayEngine, childEngine := tree.NewStreamTreeEngine(), tree.NewStreamTreeEngine()
	relayEngine.ApplyManifest(manifest)
	childEngine.ApplyManifest(manifest)

	relaySender := &mockSender{}
	r := NewMediaDispatcher(relay, relaySender, nil, relayEngine)
	defer r.Close()
	require.NoError(t, r.SetRoomKey(key))

	consumer := &mockConsumer{}
	c := NewMediaDispatcher(child, &mockSender{}, consumer, childEngine)
	defer c.Close()
	require.NoError(t, c.SetRoomKey(key))
	c.SetStreamWatching("s1", true)
	var losses atomic.Int32
	c.OnVideoLoss = func(string, types.PeerID) { losses.Add(1) }
	nacks := make(chan []NackEntry, 4)
	c.OnVideoNack = func(streamID string, lost []NackEntry) {
		assert.Equal(t, "s1", streamID)
		nacks <- lost
	}

	// the relay forwards three two-fragment units; fragment 1 of seq 2 never reaches the child
	for seq := uint32(1); seq <= 3; seq++ {
		frags, err := SealUnit(&MediaPacket{Kind: FrameVideo, Seq: seq, Broadcaster: bcast, StreamID: "s1", Payload: bytes.Repeat([]byte{byte(seq)}, 1800)}, key)
		require.NoError(t, err)
		require.Len(t, frags, 2)
		for _, f := range frags {
			require.NoError(t, r.ProcessIncomingVideo(f, bcast))
		}
	}
	require.Eventually(t, func() bool { return len(relaySender.to(child)) == 6 }, time.Second, 5*time.Millisecond)
	for _, f := range relaySender.to(child) {
		if p, _ := Decode(f.data); p.Seq == 2 && p.FragIdx == 1 {
			continue
		}
		require.NoError(t, c.ProcessIncomingVideo(f.data, relay))
	}
	_, v := consumer.counts()
	require.Equal(t, 2, v)

	var lost []NackEntry
	select {
	case lost = <-nacks:
	case <-time.After(reorderWindow):
		t.Fatal("no NACK before the reorder window ran out")
	}
	require.Equal(t, []NackEntry{{Seq: 2, Have: 1}}, lost, "the child already holds fragment 0")

	assert.Empty(t, r.ServeNack(stranger, "s1", lost), "only children may pull from the ring")
	assert.Zero(t, r.Stats().Retransmitted)

	assert.Empty(t, r.ServeNack(child, "s1", lost), "the relay has the unit, nothing to ask upstream")
	require.Eventually(t, func() bool { return len(relaySender.to(child)) == 7 }, time.Second, 5*time.Millisecond)
	resent := relaySender.to(child)[6]
	p, err := Decode(resent.data)
	require.NoError(t, err)
	assert.Equal(t, uint32(2), p.Seq)
	assert.Equal(t, uint8(1), p.FragIdx)
	assert.False(t, resent.reliable, "resent fragments ride datagrams like the original")
	require.NoError(t, c.ProcessIncomingVideo(resent.data, relay))

	_, v = consumer.counts()
	assert.Equal(t, 3, v)
	assert.Equal(t, bytes.Repeat([]byte{2}, 1800), consumer.videoPackets[2].Payload)
	time.Sleep(reorderWindow + 100*time.Millisecond)
	assert.Zero(t, losses.Load(), "a recovered unit needs no keyframe")
	assert.Equal(t, uint64(1), r.Stats().Retransmitted)
	assert.Positive(t, c.Stats().NackedUnits)

	// a unit the relay never got either is passed upstream, once per holdoff
	up := r.ServeNack(child, "s1", []NackEntry{{Seq: 40}})
	assert.Equal(t, []NackEntry{{Seq: 40}}, up)
	assert.Empty(t, r.ServeNack(child, "s1", []NackEntry{{Seq: 40}}), "already asked a moment ago")
}

func TestFragRing_EvictsOldFragments(t *testing.T) {
	r := newFragRing()
	now := time.Now()
	r.put("s", 1, 0, 2, []byte("a"), ringLayer{}, now)
	r.put("s", 1, 1, 2, []byte("b"), ringLayer{}, now)
	r.put("s", 2, 0, 1, []byte("c"), ringLayer{}, now.Add(retransmitWindow/2))

	send, held, complete := r.lookup("s", 1, 0b01, now)
	assert.Equal(t, [][]byte{[]byte("b")}, send)
	assert.Equal(t, uint16(0b11), held)
	assert.True(t, complete)

	_, _, complete = r.lookup("s", 1, 0, now.Add(retransmitWindow))
	assert.False(t, complete, "too old to resend")
	r.expire(now.Add(retransmitWindow))
	assert.Len(t, r.units, 1)
	send, _, _ = r.lookup("s", 2, 0, now.Add(retransmitWindow))
	assert.Len(t, send, 1)
}

func TestOutbox_SlowPeerDoesNotBlockOthersAndFallsBack(t *testing.T) {
	slow, fast := pid(1), pid(2)
	gate := make(chan struct{})
	sender := &mockSender{block: map[types.PeerID]chan struct{}{slow: gate}}
	ob := NewOutbox(sender)
	defer ob.Close()

	for i := 0; i < videoQueueLen+500; i++ {
		ob.Send(slow, ClassVideo, transport.MediaVideo, []byte{1})
	}
	for i := 0; i < 50; i++ {
		ob.Send(fast, ClassVideo, transport.MediaVideo, []byte{2})
	}
	assert.Eventually(t, func() bool { return len(sender.to(fast)) == 50 }, time.Second, 5*time.Millisecond)
	assert.Greater(t, ob.Stats().Dropped[ClassVideo], uint64(400), "slow peer sheds load instead of buffering forever")
	close(gate)

	big := &mockSender{tooBig: true}
	ob2 := NewOutbox(big)
	defer ob2.Close()
	ob2.Send(fast, ClassAudio, transport.MediaAudio, []byte{3})
	assert.Eventually(t, func() bool { f := big.to(fast); return len(f) == 1 && f[0].reliable }, time.Second, 5*time.Millisecond)
}

func TestOutbox_ControlBeforeMedia(t *testing.T) {
	p := pid(1)
	gate := make(chan struct{})
	sender := &mockSender{block: map[types.PeerID]chan struct{}{p: gate}}
	ob := NewOutbox(sender)
	defer ob.Close()

	ob.Send(p, ClassVideo, transport.MediaVideo, []byte("v0")) // occupies the worker
	time.Sleep(20 * time.Millisecond)
	for i := 0; i < 5; i++ {
		ob.Send(p, ClassVideo, transport.MediaVideo, []byte("v"))
	}
	ob.Send(p, ClassAudio, transport.MediaAudio, []byte("a"))
	ob.Send(p, ClassControl, transport.Signal, []byte("c"))
	close(gate)

	assert.Eventually(t, func() bool { return sender.count() == 8 }, time.Second, 5*time.Millisecond)
	f := sender.to(p)
	assert.Equal(t, "v0", string(f[0].data))
	assert.Equal(t, "c", string(f[1].data))
	assert.Equal(t, "a", string(f[2].data))
}

func BenchmarkDispatcher_Relay4K(b *testing.B) {
	bcast, self := pid(1), pid(2)
	key := newKey(b)
	engine := tree.NewStreamTreeEngine()
	children := []types.PeerID{pid(3), pid(4), pid(5)}
	engine.ApplyManifest(&tree.StreamManifest{
		StreamID: "s", Broadcaster: bcast, Epoch: 2,
		ParentMap:        map[types.PeerID]types.PeerID{self: bcast},
		DistributionTree: map[types.PeerID][]types.PeerID{bcast: {self}, self: children},
	})
	d := NewMediaDispatcher(self, &mockSender{}, nil, engine)
	defer d.Close()
	_ = d.SetRoomKey(key)
	base, _ := SealUnit(&MediaPacket{Kind: FrameVideo, Seq: 0, Broadcaster: bcast, StreamID: "s", Payload: make([]byte, 900)}, key)
	raw := make([]byte, len(base[0]))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		copy(raw, base[0])
		binary.BigEndian.PutUint32(raw[2:6], uint32(i)) // relays never decrypt, so a fresh seq is enough
		_ = d.ProcessIncomingVideo(raw, bcast)
	}
}

// The sound of a stream rides the stream's tree: relayed to the children, played only while
// watching, never counted as video loss and never kept in the retransmission ring.
func TestMediaDispatcher_StreamAudioFollowsTheStreamTree(t *testing.T) {
	bcast, self, child := pid(1), pid(2), pid(3)
	key := newKey(t)
	engine := tree.NewStreamTreeEngine()
	engine.ApplyManifest(&tree.StreamManifest{
		StreamID: "s1", Broadcaster: bcast, Epoch: 2, Subscribers: []types.PeerID{self, child},
		ParentMap:        map[types.PeerID]types.PeerID{self: bcast, child: self},
		DistributionTree: map[types.PeerID][]types.PeerID{bcast: {self}, self: {child}},
	})
	sender := &mockSender{}
	consumer := &mockConsumer{}
	d := NewMediaDispatcher(self, sender, consumer, engine)
	defer d.Close()
	require.NoError(t, d.SetRoomKey(key))
	var losses atomic.Int32
	d.OnVideoLoss = func(string, types.PeerID) { losses.Add(1) }

	send := func(kind FrameKind, seq uint32, b byte) {
		frags, err := SealUnit(&MediaPacket{Kind: kind, Seq: seq, Broadcaster: bcast, StreamID: "s1", Payload: bytes.Repeat([]byte{b}, 200)}, key)
		require.NoError(t, err)
		for _, f := range frags {
			require.NoError(t, d.ProcessIncomingVideo(f, bcast))
		}
	}

	send(FrameStreamAudio, 1, 0xA1) // not watching: relay only
	assert.Eventually(t, func() bool { return len(sender.to(child)) == 1 }, time.Second, 5*time.Millisecond)
	_, v := consumer.counts()
	assert.Equal(t, 0, v)

	d.SetStreamWatching("s1", true)
	send(FrameStreamAudio, 2, 0xA2)
	send(FrameVideo, 2, 0xB2) // same seq, other kind: both are new
	send(FrameStreamAudio, 9, 0xA9)
	_, v = consumer.counts()
	require.Equal(t, 3, v)
	assert.Equal(t, FrameStreamAudio, consumer.videoPackets[0].Kind)
	assert.Equal(t, bytes.Repeat([]byte{0xA2}, 200), consumer.videoPackets[0].Payload)
	assert.Equal(t, FrameVideo, consumer.videoPackets[1].Kind)
	time.Sleep(reorderWindow + 100*time.Millisecond)
	assert.Equal(t, int32(0), losses.Load(), "a gap in stream audio is not video loss")
	sent, _, _ := d.ring.lookup("s1", 9, 0, time.Now())
	assert.Empty(t, sent, "stream audio is not kept for NACKs")
	assert.Equal(t, uint64(2), d.StreamStats()["s1"].SoundDelivered, "the summary counts the sound played here")
}

func TestMediaDispatcher_BroadcastLocalStreamAudio(t *testing.T) {
	self, child := pid(1), pid(2)
	key := newKey(t)
	engine := tree.NewStreamTreeEngine()
	engine.ApplyManifest(&tree.StreamManifest{
		StreamID: "s1", Broadcaster: self, Epoch: 1, Subscribers: []types.PeerID{child},
		ParentMap:        map[types.PeerID]types.PeerID{child: self},
		DistributionTree: map[types.PeerID][]types.PeerID{self: {child}},
	})
	sender := &mockSender{}
	d := NewMediaDispatcher(self, sender, nil, engine)
	defer d.Close()
	require.NoError(t, d.SetRoomKey(key))

	require.NoError(t, d.BroadcastLocalStreamAudio("s1", []byte("opus")))
	require.Eventually(t, func() bool { return len(sender.to(child)) == 1 }, time.Second, 5*time.Millisecond)
	f := sender.to(child)[0]
	assert.Equal(t, transport.MediaVideo, f.kind, "it travels the stream path")
	p, err := Decode(f.data)
	require.NoError(t, err)
	assert.Equal(t, FrameStreamAudio, p.Kind)
	assert.Equal(t, "s1", p.StreamID)
	assert.Equal(t, uint64(1), d.StreamStats()["s1"].SoundSent, "the summary counts the sound sent")
}

// Media from a peer the voice tree does not name is dropped: neither delivered, relayed, nor let
// into the replay windows, whoever it claims to come from.
func TestMediaDispatcher_DropsMediaFromOutsideTheCall(t *testing.T) {
	coord, self, leaf, outsider := pid(1), pid(2), pid(3), pid(7)
	key := newKey(t)
	sender, consumer := &mockSender{}, &mockConsumer{}
	d := NewMediaDispatcher(self, sender, consumer, tree.NewStreamTreeEngine())
	defer d.Close()
	require.NoError(t, d.SetRoomKey(key))
	d.SetVoiceManifest(&tree.TreeManifest{
		Coordinator: coord,
		ParentMap:   map[types.PeerID]tree.ParentAssignment{self: {PrimaryParent: coord}, leaf: {PrimaryParent: self}},
		ChildrenMap: map[types.PeerID][]types.PeerID{coord: {self}, self: {leaf}},
	})

	// an outsider relays, and one claims to be the coordinator: both dropped
	frags, err := SealUnit(&MediaPacket{Kind: FrameAudio, Seq: 1, Broadcaster: outsider, StreamID: "voice", Payload: []byte("x")}, key)
	require.NoError(t, err)
	require.NoError(t, d.ProcessIncomingAudio(frags[0], outsider))
	frags, _ = SealUnit(&MediaPacket{Kind: FrameAudio, Seq: 1 << 30, Broadcaster: coord, StreamID: "voice", Payload: []byte("forged")}, key)
	require.NoError(t, d.ProcessIncomingAudio(frags[0], outsider))
	time.Sleep(50 * time.Millisecond)
	a, _ := consumer.counts()
	assert.Equal(t, 0, a, "nothing from outside the call is played")
	assert.Empty(t, sender.to(leaf), "nor relayed")

	// the coordinator's real audio still gets through
	frags, _ = SealUnit(&MediaPacket{Kind: FrameAudio, Seq: 2, Broadcaster: coord, StreamID: "voice", Payload: []byte("real")}, key)
	require.NoError(t, d.ProcessIncomingAudio(frags[0], coord))
	assert.Eventually(t, func() bool { a, _ := consumer.counts(); return a == 1 }, time.Second, 5*time.Millisecond)
}
